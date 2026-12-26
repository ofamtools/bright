package gittrack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Unfinished is what is needed to go on with a removal that was cut off, by a crash or an
// upgrade for example. It holds the real paths, whatever the record of the worktree says.
type Unfinished struct {
	Home   string    `json:"home"`   // where the worktree belongs
	Aside  string    `json:"aside"`  // where it is while it is being removed
	Admin  string    `json:"admin"`  // what git knows of it alone
	Repo   string    `json:"repo"`   //
	Branch string    `json:"branch"` //
	Tip    string    `json:"tip"`    // of the branch, empty when that is not to go
	Head   string    `json:"head"`   // the commit that was checked out
	Index  string    `json:"index"`  // a hash of what was staged
	Source string    `json:"source"` // the commit that has all files as they were
	At     time.Time `json:"at"`     // when it was all copied
	Kept   Kept      `json:"kept"`
}

func (k keeper) unfinished(before reading, kept Kept) Unfinished {
	u := Unfinished{
		Home: k.home, Aside: k.home + AsideSuffix, Admin: k.admin, Repo: k.repo, Branch: k.branch, Tip: before.tips.branch,
		Head: before.tips.head, Index: hashOf(before.staged), Source: before.tips.head, At: time.Now(), Kept: kept,
	}
	if len(before.files) > 0 {
		u.Source = kept.Ref + "/files"
	}
	return u
}

func (u Unfinished) keeper() keeper {
	return keeper{
		git: newGitDir(u.Aside, "GIT_DIR="+u.Admin, "GIT_WORK_TREE="+u.Aside), path: u.Aside, home: u.Home, admin: u.Admin, repo: u.Repo, branch: u.Branch,
	}
}

// Check says why this cannot be what a removal has saved.
func (u Unfinished) Check(ctx context.Context) error {
	if !filepath.IsAbs(u.Home) || u.Aside != u.Home+AsideSuffix {
		return errors.New("it does not say which folder it is about")
	}
	common, err := commonDir(ctx, u.Repo)
	if err != nil {
		return fmt.Errorf("the repo %q cannot be read: %w", u.Repo, err)
	}
	if !filepath.IsAbs(u.Admin) || canonical(filepath.Dir(u.Admin)) != filepath.Join(common, "worktrees") {
		return fmt.Errorf("%q is not a worktree of %s", u.Admin, u.Repo)
	}
	return nil
}

// HoldsWorktree reports whether a folder is a worktree, of whatever repo.
func HoldsWorktree(folder string) bool {
	_, err := os.Lstat(filepath.Join(folder, ".git"))
	return err == nil
}

// Is reports whether the folder is where the worktree belongs.
func (u Unfinished) Is(folder string) bool {
	return canonical(folder) == canonical(u.Home) || sameFolder(folder, u.Home)
}

var keptRef = regexp.MustCompile(KeptRefs + `[^/\s]+/(files|branch|head)`)

// CopyIsThere reports whether git still has all copies that a text names.
func CopyIsThere(ctx context.Context, repo, text string) bool {
	for _, ref := range keptRef.FindAllString(text, -1) {
		if !newGitDir(repo).ok(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}") {
			return false
		}
	}
	return true
}

// withoutLost takes out what was copied and is not there any more. What only that copy had is
// not deleted then.
func (u Unfinished) withoutLost(ctx context.Context) Unfinished {
	u.Kept.Notes, u.Kept.Restore = slices.Clone(u.Kept.Notes), slices.Clone(u.Kept.Restore)
	there := 0
	for ref, commit := range u.Kept.Refs {
		if out, _ := newGitDir(u.Repo).run(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); out == commit {
			there++
			continue
		}
		note := "somebody deleted the copy " + ref + ", so it cannot be brought back from there"
		switch {
		case ref == u.Source:
			u.Source = u.Head
		case strings.HasSuffix(ref, "/branch"):
			u.Tip = ""
			note += ". The branch " + u.Branch + " is left alone"
		case strings.HasSuffix(ref, "/head"):
			note += ". Git may still have its commit " + commit
		}
		u.Kept.Notes = append(u.Kept.Notes, note)
		u.Kept.Restore = slices.DeleteFunc(u.Kept.Restore, func(command string) bool { return strings.HasSuffix(command, " "+ref) })
	}
	if there == 0 {
		u.Kept.Ref = ""
	}
	return u
}

// InPlace reports whether the worktree is where it belongs, so that nothing is unfinished.
func (u Unfinished) InPlace() bool {
	_, err := os.Lstat(u.Aside)
	return errors.Is(err, fs.ErrNotExist) && u.keeper().isIn(u.Home)
}

// Where is the folder with what is left of the worktree.
func (u Unfinished) Where() string {
	if _, err := os.Lstat(u.Aside); err == nil {
		return u.Aside
	}
	return u.Home
}

// Resume brings a removal that was cut off to an end. While no file was deleted the worktree is
// put back, which back tells. It does so too when a worktree is there again: that is another
// matter then. After that it goes on, and deletes only what is byte for byte in
// the copy or in the last commit.
func Resume(ctx context.Context, u Unfinished) (back bool, kept Kept, err error) {
	if err := u.Check(ctx); err != nil {
		return false, u.Kept, err
	}
	ctx = context.WithoutCancel(ctx)
	u = u.withoutLost(ctx)
	k := u.keeper()
	_, err = os.Lstat(u.Aside)
	switch {
	case HoldsWorktree(u.Home) && !k.isIn(u.Home), err == nil && k.isIn(u.Home):
		return true, Kept{}, nil // a new one, which is not to be touched for the old one
	case errors.Is(err, fs.ErrNotExist) && k.isIn(u.Home):
		return true, Kept{}, k.unlock(ctx)
	case errors.Is(err, fs.ErrNotExist): // only what git knows is left
		kept, err = k.delete(ctx, snapshot{}, u.Tip, u.Kept)
		return false, kept, err
	case err != nil:
		return false, u.Kept, err
	case k.isIn(u.Aside):
		return true, Kept{}, k.moveBack(ctx)
	}
	if !k.isOurs() { // git knows it no more, so all was deleted that could be
		kept, err = k.delete(ctx, snapshot{}, u.Tip, u.Kept)
		return false, kept, err
	}
	same, err := k.has(ctx, u.Index, u.Head)
	if err != nil {
		return false, u.Kept, err
	}
	if !same {
		// Something was staged or committed at the last moment, so nothing was deleted yet.
		if err := os.WriteFile(filepath.Join(u.Aside, ".git"), []byte("gitdir: "+u.Admin+"\n"), 0o644); err != nil {
			return false, u.Kept, err
		}
		return true, Kept{}, k.moveBack(ctx)
	}
	disk, err := k.copied(ctx, u.Source)
	if err != nil {
		return false, u.Kept, err
	}
	disk.spare(u.Aside, u.At) // nobody was told of what came later
	kept, err = k.delete(ctx, disk, u.Tip, u.Kept)
	return false, kept, err
}

// has reports whether this is staged, and checked out.
func (k keeper) has(ctx context.Context, index, head string) (bool, error) {
	now, err := k.git.output(ctx, "", "ls-files", "-s", "-z")
	return hashOf(now) == index && k.commitOf(ctx, k.git, "HEAD") == head, err
}

// copied is what is left of the folder, but only the files that a commit has as they are.
func (k keeper) copied(ctx context.Context, commit string) (snapshot, error) {
	disk, err := k.look(ctx, false)
	if err != nil {
		return disk, err
	}
	in := map[string]indexEntry{}
	if commit != "" {
		out, err := k.git.output(ctx, "", "ls-tree", "-r", "-z", commit)
		if err != nil {
			return disk, err
		}
		for entry := range strings.SplitSeq(out, "\x00") {
			meta, path, ok := strings.Cut(entry, "\t")
			if f := strings.Fields(meta); ok && len(f) == 3 {
				in[path] = indexEntry{f[0], f[2]}
			}
		}
	}
	files := map[string]diskFile{}
	for path := range disk.paths() {
		if _, ok := in[path]; ok {
			files[path] = diskFile{}
		}
	}
	if err := k.hash(ctx, files, false); err != nil {
		return disk, err
	}
	right := map[string]bool{}
	var names []string
	var list strings.Builder
	for path, f := range files {
		if f.mode != in[path].mode {
			continue
		}
		if right[path] = f.hash == in[path].hash; !right[path] && f.mode != "120000" {
			names = append(names, path)
			list.WriteString(quoted(path) + "\n")
		}
	}
	// Git may have changed line endings and the like when it wrote them to disk.
	if len(names) > 0 {
		out, err := k.git.output(ctx, list.String(), "hash-object", "--stdin-paths")
		if err != nil {
			return disk, err
		}
		hashes := strings.Fields(out)
		if len(hashes) != len(names) {
			return disk, fmt.Errorf("git did not read all files in %s", k.path)
		}
		for i, path := range names {
			right[path] = hashes[i] == in[path].hash
		}
	}
	disk.only(right)
	return disk, nil
}
