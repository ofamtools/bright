package gitwork

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/gittrack"
)

// Clash is two branches that change the same places.
type Clash struct {
	Branch string   `json:"branch"`
	With   string   `json:"with"`
	Files  []string `json:"files"`
}

// MergedSet is what came of putting branches together.
type MergedSet struct {
	Folder  string   `json:"folder"`
	Commit  string   `json:"commit"`
	Base    string   `json:"base"`    // the commit they were put on
	Merged  []string `json:"merged"`  // by name, in order
	Commits []string `json:"commits"` // of those, in the same order
	Clashed []string `json:"clashed"` // by name
	Clashes []Clash  `json:"clashes"` // why
	Kept    string   `json:"kept"`    // where a copy is of what was in the folder before
}

// mergeTree merges two commits in memory. With clashes the tree has the marks in it.
func (r *Repo) mergeTree(ctx context.Context, c call, ours, theirs string) (tree string, clashes []string, err error) {
	out, err := r.run(ctx, c, "merge-tree", "--write-tree", "-z", "--name-only", "--no-messages", ours, theirs)
	if err != nil && exitCode(err) != 1 {
		return "", nil, err
	}
	list := nulList(out)
	if len(list) == 0 {
		return "", nil, errors.New("git merge-tree gave no answer")
	}
	return list[0], list[1:], nil
}

func (r *Repo) commitTree(ctx context.Context, c call, tree, message string, parents ...string) (string, error) {
	args := []string{"commit-tree", tree}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	return r.run(ctx, c, append(args, "-m", message)...)
}

// join puts one branch on a commit. What is in it already makes no new commit.
func (r *Repo) join(ctx context.Context, c call, on string, branch point) (commit string, clashes []string, err error) {
	if _, err := r.run(ctx, c, "merge-base", "--is-ancestor", branch.commit, on); err == nil {
		return on, nil, nil
	}
	tree, clashes, err := r.mergeTree(ctx, c, on, branch.commit)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", branch.name, err)
	}
	if len(clashes) > 0 {
		return "", clashes, nil
	}
	commit, err = r.commitTree(ctx, c, tree, "Merge "+branch.name, on, branch.commit)
	return commit, nil, err
}

// CheckClash says which branches clash with the base, and which of the others clash with each
// other when both are on the base. Nothing is written into the repo.
func (r *Repo) CheckClash(ctx context.Context, base string, branches []string) ([]Clash, error) {
	list, err := r.findAll(ctx, branches)
	if err != nil {
		return nil, err
	}
	on, err := r.base(ctx, base)
	if err != nil {
		return nil, err
	}
	c, done, err := r.scratch(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	out := []Clash{}
	joined := make([]string, len(list)) // each one alone on the base
	for i, b := range list {
		commit, files, err := r.join(ctx, c, on.commit, b)
		if err != nil {
			return nil, err
		}
		if joined[i] = commit; len(files) > 0 {
			out = append(out, Clash{Branch: b.name, With: on.name, Files: files})
		}
	}
	for i, b := range list {
		for j, earlier := range list[:i] {
			if joined[i] == "" || joined[j] == "" {
				continue
			}
			_, files, err := r.join(ctx, c, joined[j], b)
			if err != nil {
				return nil, err
			}
			if len(files) > 0 {
				out = append(out, Clash{Branch: b.name, With: earlier.name, Files: files})
			}
		}
	}
	return out, nil
}

// MergeSet puts the branches on the base, one after the other, and leaves out what clashes with
// those before it. The result is checked out on no branch, in a folder of its own.
func (r *Repo) MergeSet(ctx context.Context, base string, branches []string, into string) (MergedSet, error) {
	list, err := r.findAll(ctx, branches)
	if err != nil {
		return MergedSet{}, err
	}
	on, err := r.base(ctx, base)
	if err != nil {
		return MergedSet{}, err
	}
	set := MergedSet{Commit: on.commit, Base: on.commit, Merged: []string{}, Commits: []string{}, Clashed: []string{}, Clashes: []Clash{}}
	var in []point
	for _, b := range list {
		commit, files, err := r.join(ctx, call{}, set.Commit, b)
		if err != nil {
			return MergedSet{}, err
		}
		if len(files) > 0 {
			set.Clashed = append(set.Clashed, b.name)
			set.Clashes = append(set.Clashes, Clash{Branch: b.name, With: r.clashesWith(ctx, on, in, b), Files: files})
			continue
		}
		set.Commit, in = commit, append(in, b)
		set.Merged, set.Commits = append(set.Merged, b.name), append(set.Commits, b.commit)
	}
	set.Folder, set.Kept, err = r.checkout(ctx, into, set.Commit)
	return set, err
}

// clashesWith names the one that a branch clashes with, when it is one alone.
func (r *Repo) clashesWith(ctx context.Context, base point, in []point, b point) string {
	if _, files, err := r.join(ctx, call{}, base.commit, b); err != nil || len(files) > 0 {
		return base.name
	}
	var names []string
	for _, other := range in {
		commit, _, err := r.join(ctx, call{}, base.commit, other)
		if err == nil && commit != "" {
			if _, files, err := r.join(ctx, call{}, commit, b); err == nil && len(files) > 0 {
				return other.name
			}
		}
		names = append(names, other.name)
	}
	return strings.Join(names, " and ")
}

// ownNote is in what git knows of a folder that Bright made for branches it put together.
const ownNote = "bright-merge-set.json"

type ownFolder struct {
	Commit string `json:"commit"`
	Done   bool   `json:"done"` // false: Bright was stopped while it filled the folder
}

func readOwn(admin string) (own ownFolder, ok bool) {
	raw, err := os.ReadFile(filepath.Join(admin, ownNote))
	return own, err == nil && json.Unmarshal(raw, &own) == nil
}

func (o ownFolder) finished() bool { return o.Done }

func (o ownFolder) write(admin string) error {
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	name := filepath.Join(admin, ownNote)
	if err := os.WriteFile(name+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}

// IsOwnFolder reports whether MergeSet made this folder.
func (r *Repo) IsOwnFolder(ctx context.Context) bool {
	top, admin, err := r.top(ctx)
	if err != nil || gittrack.Canonical(top) != gittrack.Canonical(r.dir) {
		return false
	}
	raw, rerr := os.ReadFile(filepath.Join(admin, ownNote))
	return rerr == nil && len(raw) > 0
}

// checkout makes the folder with a commit in it. kept says where a copy is of what was in the
// folder before and in no branch.
func (r *Repo) checkout(ctx context.Context, into, commit string) (folder, kept string, err error) {
	if into == "" {
		common, err := r.common(ctx)
		if err != nil {
			return "", "", err
		}
		repo := strings.TrimSuffix(common, "/.git")
		parent := filepath.Join(filepath.Dir(repo), ".bright-worktrees")
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return "", "", err
		}
		if into, err = os.MkdirTemp(parent, filepath.Base(repo)+"-together-"); err != nil {
			return "", "", err
		}
	} else if kept, err = r.makeRoom(ctx, into, commit); err != nil {
		return "", "", err
	}
	return into, kept, r.addFolder(ctx, into, commit)
}

func (r *Repo) addFolder(ctx context.Context, folder, commit string) (err error) {
	if _, err := r.git(ctx, "-c", noHooks, "worktree", "add", "--quiet", "--detach", "--no-checkout", "--", folder, commit); err != nil {
		_ = os.Remove(folder) // only when it is empty
		return err
	}
	defer func() {
		if err != nil { // it was made a moment ago, and nobody else knows it
			_, rerr := r.git(context.WithoutCancel(ctx), "worktree", "remove", "--force", "--", folder)
			err = errors.Join(err, rerr)
		}
	}()
	in := r.at(folder)
	_, admin, err := in.top(ctx)
	if err != nil {
		return err
	}
	if err := (ownFolder{Commit: commit}).write(admin); err != nil {
		return err
	}
	if _, err := in.git(ctx, "-c", noHooks, "reset", "--quiet", "--hard", commit); err != nil {
		return err
	}
	return ownFolder{Commit: commit, Done: true}.write(admin)
}

// makeRoom takes away a folder that MergeSet made earlier. Any other one stays, and so does one
// with something in it that is not committed.
func (r *Repo) makeRoom(ctx context.Context, into, commit string) (kept string, err error) {
	if !filepath.IsAbs(into) {
		return "", fmt.Errorf("the folder has to begin at /: %s", into)
	}
	entries, err := os.ReadDir(into)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(entries) == 0 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	foreign := fmt.Errorf("%s is there already, and Bright did not make it for this. Name another folder, or none", into)
	in := r.at(into)
	if !in.IsOwnFolder(ctx) {
		return "", foreign
	}
	mine, merr := r.common(ctx)
	its, ierr := in.common(ctx)
	_, admin, err := in.top(ctx)
	if merr != nil || ierr != nil || err != nil || mine != its {
		return "", foreign
	}
	if in.ok(ctx, "symbolic-ref", "--quiet", "HEAD") {
		return "", fmt.Errorf("somebody made a branch in %s: it stays as it is", into)
	}
	if own, ok := readOwn(admin); !ok || own.finished() {
		files, err := in.open(ctx)
		if err != nil {
			return "", err
		}
		if len(files) > 0 {
			return "", fmt.Errorf("%s stays as it is, because this is not committed there: %s", into, some(files))
		}
	}
	// With a copy of what is in no branch, such as the texts of a release that failed.
	gone, err := gittrack.Remove(ctx, gittrack.Removal{Worktree: into, Base: commit, Name: filepath.Base(into), Force: true})
	return gone.Ref, err
}
