package gitwork

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Leaving is a branch that went out and is to go, and what of it is still there.
type Leaving struct {
	Name       string
	Folder     string // the checkout that it is open in
	Main       bool   // that is the main folder of the repo
	Here       string // its commit here, empty when it is gone
	There      string // its commit on the remote, empty when it is not there
	Stays      string // why nothing of it may go
	StaysThere string // why only the branch on the remote may not go
}

// Leavings looks at branches after they went out. Each one is a name, or name:commit with the
// commit that went out: then a branch that stands anywhere else stays. Without the commit, one
// that has nothing of its own stays too, as it can be a new branch with an old name.
func (r *Repo) Leavings(ctx context.Context, branches []string) ([]Leaving, error) {
	if len(branches) == 0 {
		return nil, errors.New("name the branches that went out")
	}
	mainName, err := r.mainBranch(ctx)
	if err != nil {
		return nil, err
	}
	main, offline := r.base(ctx, mainName)
	if offline != nil { // what is known here is enough for what is here
		if main, err = r.find(ctx, mainName); err != nil {
			return nil, err
		}
	}
	there := map[string]string{}
	if r.hasRemote(ctx) && offline == nil {
		there, offline = r.remoteRefs(ctx, "refs/heads/*")
	}
	folders, err := r.folders(ctx)
	if err != nil {
		return nil, err
	}
	line, err := r.git(ctx, "rev-list", "--first-parent", main.commit)
	if err != nil {
		return nil, err
	}
	onMain := map[string]bool{} // the commits that main itself stood at
	for commit := range strings.Lines(line) {
		onMain[strings.TrimSpace(commit)] = true
	}
	var out []Leaving
	for _, entry := range branches {
		name, pin, pinned := strings.Cut(entry, ":")
		if err := checkName(name); err != nil {
			return nil, err
		}
		if pinned && !commitID.MatchString(pin) {
			return nil, fmt.Errorf("%q is not a commit", pin)
		}
		l := Leaving{Name: name, Here: r.commitOf(ctx, "refs/heads/"+name), There: there["refs/heads/"+name]}
		if f, ok := folders[name]; ok {
			l.Folder, l.Main = f.at()
		}
		if pinned {
			pin = r.commitOf(ctx, pin)
		}
		switch {
		case name == strings.TrimPrefix(mainName, remote+"/") || name == "main" || name == "master":
			l.Stays = "it is the main branch"
		case pinned && pin == "" && l.Here+l.There != "":
			l.Stays = "the commit that went out is not here"
		case l.Here != "":
			l.Stays = r.whyStay(ctx, l.Here, pin, main, onMain)
		}
		switch {
		case offline != nil:
			l.StaysThere = "what is there cannot be read: " + offline.Error()
		case l.There == "":
		case r.commitOf(ctx, l.There) == "" || !r.contains(ctx, l.There, main.commit):
			l.StaysThere = "it has commits there that are not in " + main.name
		case pin != "" && !r.contains(ctx, l.There, pin):
			l.StaysThere = "it has newer commits there than the one that went out"
		case pin == "" && l.Here == "" && onMain[l.There]:
			l.StaysThere = noWork
		}
		out = append(out, l)
	}
	return out, nil
}

const noWork = "it has no commit of its own, so it can be a new branch. Say which commit went out, and it goes"

// whyStay is empty when a branch at this commit may go.
func (r *Repo) whyStay(ctx context.Context, tip, pin string, main point, onMain map[string]bool) string {
	switch {
	case pin != "" && tip != pin && r.contains(ctx, pin, tip):
		return "it has newer commits than the one that went out"
	case pin != "" && tip != pin:
		return "it stands at another commit than the one that went out: " + short(tip)
	case !r.contains(ctx, tip, main.commit):
		return "it has commits that are not in " + main.name
	case pin == "" && onMain[tip]:
		return noWork
	}
	return ""
}

type folder struct {
	path string
	main bool
}

func (f folder) at() (path string, main bool) { return f.path, f.main }

// folders are the checkouts that are on disk, by the branch that is open in them.
func (r *Repo) folders(ctx context.Context) (map[string]folder, error) {
	out, err := r.git(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	list := map[string]folder{}
	for i, block := range strings.Split(strings.TrimRight(out, "\x00"), "\x00\x00") {
		path, branch, gone := "", "", false
		for _, line := range nulList(block) {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				path = value
			case "branch":
				branch = strings.TrimPrefix(value, "refs/heads/")
			case "prunable":
				gone = true
			}
		}
		if branch != "" && !gone {
			list[branch] = folder{path: path, main: i == 0}
		}
	}
	return list, nil
}

// DropBranch deletes a branch here, if it is still at this commit and open in no folder.
func (r *Repo) DropBranch(ctx context.Context, name, commit string) error {
	if err := checkName(name); err != nil {
		return err
	}
	folders, err := r.folders(ctx)
	if err != nil {
		return err
	}
	if f, ok := folders[name]; ok {
		path, _ := f.at()
		return fmt.Errorf("it is open in %s", path)
	}
	if r.commitOf(ctx, "refs/heads/"+name) == "" {
		return nil
	}
	if _, err := r.git(ctx, "update-ref", "-d", "refs/heads/"+name, commit); err != nil {
		return err
	}
	_, _ = r.git(ctx, "config", "--local", "--remove-section", "branch."+name) // often there is none
	return nil
}

// DropPushed deletes a branch on the remote, if it is still at this commit there. The remote
// refuses it otherwise: that is what --force-with-lease with a commit asks for, and nothing more.
func (r *Repo) DropPushed(ctx context.Context, name, commit string) error {
	if err := checkName(name); err != nil {
		return err
	}
	main, err := r.mainBranch(ctx)
	if err != nil {
		return err
	}
	if slices.Contains([]string{"main", "master", strings.TrimPrefix(main, remote+"/")}, name) {
		return errors.New("the main branch is never deleted")
	}
	ref := "refs/heads/" + name
	return r.send(ctx, []string{"--force-with-lease=" + ref + ":" + commit}, ":"+ref)
}

// Holds reports whether a commit that is known here by its full name has all of a local branch.
func (r *Repo) Holds(ctx context.Context, ref, branch string) bool {
	tip := r.commitOf(ctx, "refs/heads/"+branch)
	return tip != "" && r.commitOf(ctx, ref) != "" && r.contains(ctx, tip, ref)
}
