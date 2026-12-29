package gitwork

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"ofam.dev/mabuchii/internal/gittrack"
)

// checkout is one folder with a checkout of the repo, as git knows it.
type checkout struct {
	folder string // empty when git does not say it in a way that can be read
	admin  string // what git knows of it alone
	first  bool   // the main folder of the repo
	branch string // open in it
}

func (c checkout) path() string   { return c.folder }
func (c checkout) record() string { return c.admin }
func (c checkout) isMain() bool   { return c.first }
func (c checkout) on() string     { return c.branch }

func (c checkout) place() string {
	if c.folder == "" {
		return c.admin
	}
	return c.folder
}

// missing reports whether the folder is not where git has it. One that Bright was removing when it
// was stopped is not missing: the next removal finishes that.
func (c checkout) missing() bool {
	if c.first || c.folder != "" && there(c.folder+gittrack.AsideSuffix) {
		return false
	}
	return c.folder == "" || !there(filepath.Join(c.folder, ".git"))
}

// underWay are the branches that git is in the middle of something with here, and with what. While
// a rebase runs, the folder itself is on no branch.
func (c checkout) underWay() (map[string]string, error) {
	out := map[string]string{}
	for name, what := range map[string]string{
		"rebase-merge/head-name": "a rebase", "rebase-apply/head-name": "a rebase", "rebase-merge/update-refs": "a rebase", "BISECT_START": "a bisect",
	} {
		raw, err := os.ReadFile(filepath.Join(c.admin, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(raw)) {
			branch := strings.TrimPrefix(strings.TrimSpace(line), "refs/heads/")
			if branch != "" {
				out[branch] = what // some lines are commits, and no branch is called so
			}
		}
	}
	return out, nil
}

// there is false only when nothing has the name. What cannot be looked at counts as there.
func there(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
}

// checkouts are all of them. They are read from the files of git: its own list leaves out what it
// cannot read, and that a folder is in the middle of a rebase.
func (r *Repo) checkouts(ctx context.Context) ([]checkout, error) {
	common, err := r.common(ctx)
	if err != nil {
		return nil, err
	}
	branches, main, err := r.openBranches(ctx)
	if err != nil {
		return nil, err
	}
	out := []checkout{{folder: main, admin: common, first: true, branch: branches[gittrack.Canonical(main)]}}
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range entries {
		admin := filepath.Join(common, "worktrees", e.Name())
		folder, err := linkedFolder(admin)
		if err != nil {
			return nil, err
		}
		branch, known := branches[gittrack.Canonical(folder)]
		if raw, err := os.ReadFile(filepath.Join(admin, "HEAD")); !known && err == nil {
			if name, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "ref: refs/heads/"); ok {
				branch = name
			}
		}
		out = append(out, checkout{folder: folder, admin: admin, branch: branch})
	}
	return out, nil
}

// linkedFolder is where git has the checkout with this record, and empty when it does not say.
func linkedFolder(admin string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(admin, "gitdir"))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	link := strings.TrimSpace(string(raw))
	if link == "" {
		return "", nil
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(admin, link)
	}
	return filepath.Dir(link), nil
}

// openBranches are the branches that git lists as open, by folder, and the main folder.
func (r *Repo) openBranches(ctx context.Context) (branches map[string]string, main string, err error) {
	out, err := r.git(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, "", err
	}
	branches = map[string]string{}
	for i, block := range strings.Split(strings.TrimRight(out, "\x00"), "\x00\x00") {
		path := ""
		for _, line := range nulList(block) {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				if path = value; i == 0 {
					main = value
				}
			case "branch":
				branches[gittrack.Canonical(path)] = strings.TrimPrefix(value, "refs/heads/")
			}
		}
	}
	return branches, main, nil
}

// checkoutAt is the one that git has at this path, also when the folder is not there.
func (r *Repo) checkoutAt(ctx context.Context, path string) (checkout, bool, error) {
	all, err := r.checkouts(ctx)
	if err != nil {
		return checkout{}, false, err
	}
	for _, c := range all {
		if c.path() != "" && gittrack.Canonical(c.path()) == gittrack.Canonical(path) {
			return c, true, nil
		}
	}
	return checkout{}, false, nil
}

// guard knows, at one moment, what speaks against taking a branch away here. It is the only place
// that answers that. What a branch has in commits is asked apart, as it depends on what went out.
type guard struct {
	main  string            // without the remote
	heads map[string]string // the branches here, exactly as they are written; for one that is only another name, that of the branch
	other map[string]string // how a name is written here, by its lower case
	uses  map[string][]use  // by the lower case of the name, because a Mac opens feat also as Feat
}

type use struct {
	in  checkout
	why string // empty when it is only open there
}

func (u use) reason() string     { return u.why }
func (u use) checkout() checkout { return u.in }

func (r *Repo) guard(ctx context.Context, main string) (*guard, error) {
	g := &guard{main: strings.TrimPrefix(main, remote+"/"), heads: map[string]string{}, other: map[string]string{}, uses: map[string][]use{}}
	out, err := r.git(ctx, "for-each-ref", "--format=%(refname)%00%(symref)", "refs/heads")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(out) {
		ref, to, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\x00")
		g.isHere(strings.TrimPrefix(ref, "refs/heads/"), strings.TrimPrefix(to, "refs/heads/"))
	}
	all, err := r.checkouts(ctx)
	if err != nil {
		return nil, fmt.Errorf("git does not say which folders there are: %w", err)
	}
	for _, c := range all {
		busy, err := c.underWay()
		if err != nil {
			return nil, err
		}
		for branch, what := range busy {
			g.inUse(branch, use{c, fmt.Sprintf("%s of it is not finished in %s", what, c.place())})
		}
		switch {
		case c.on() == "" || busy[c.on()] != "":
		case c.missing():
			g.inUse(c.on(), use{c, fmt.Sprintf("its folder %s is not there now. Connect the disk that it is on, or if the folder is gone for good, run git worktree prune", c.place())})
		default:
			g.inUse(c.on(), use{in: c})
		}
	}
	return g, nil
}

func (g *guard) isHere(name, standsFor string) {
	g.heads[name], g.other[strings.ToLower(name)] = standsFor, name
}

func (g *guard) inUse(branch string, u use) {
	key := strings.ToLower(branch)
	g.uses[key] = append(g.uses[key], u)
}

func (g *guard) isMain(name string) bool {
	return strings.EqualFold(name, g.main) || strings.EqualFold(name, "main") || strings.EqualFold(name, "master")
}

// has reports whether there is a branch here that is written just so.
func (g *guard) has(name string) bool {
	_, ok := g.heads[name]
	return ok
}

// folder is where the branch is open, if it is.
func (g *guard) folder(name string) (checkout, bool) {
	if list := g.uses[strings.ToLower(name)]; len(list) > 0 {
		return list[0].checkout(), true
	}
	return checkout{}, false
}

// stays is why the branch may not go, and empty when nothing here speaks against it.
func (g *guard) stays(name string) string {
	if g.isMain(name) {
		return "it is the main branch"
	}
	if written := g.other[strings.ToLower(name)]; written != "" && !g.has(name) {
		return "here it is written " + written
	}
	if to := g.heads[name]; to != "" {
		return "it is only another name for " + to
	}
	list, places := g.uses[strings.ToLower(name)], []string{}
	for _, u := range list {
		if why := u.reason(); why != "" {
			return why
		}
		places = append(places, u.checkout().place())
	}
	if len(places) > 1 {
		return "it is open in more than one folder: " + strings.Join(places, ", ")
	}
	return ""
}
