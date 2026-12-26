package gittrack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Unfinished is what is needed to go on with a removal that was cut off, by a crash or an
// upgrade for example. It holds the real paths, whatever the record of the worktree says.
type Unfinished struct {
	Home   string `json:"home"`   // where the worktree belongs
	Aside  string `json:"aside"`  // where it is while it is being removed
	Admin  string `json:"admin"`  // what git knows of it alone
	Repo   string `json:"repo"`   //
	Branch string `json:"branch"` //
	Tip    string `json:"tip"`    // of the branch, empty when that is not to go
	Head   string `json:"head"`   // the commit that was checked out
	Index  string `json:"index"`  // a hash of what was staged
	Source string `json:"source"` // the commit that has all files as they were
	Kept   Kept   `json:"kept"`
}

func (k keeper) unfinished(before reading, kept Kept) Unfinished {
	u := Unfinished{
		Home: k.home, Aside: k.home + asideSuffix, Admin: k.admin, Repo: k.repo, Branch: k.branch, Tip: before.tips.branch,
		Head: before.tips.head, Index: hashOf(before.staged), Source: before.tips.head, Kept: kept,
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
// put back, which back tells. After that it goes on, and deletes only what is byte for byte in
// the copy or in the last commit.
func Resume(ctx context.Context, u Unfinished) (back bool, kept Kept, err error) {
	ctx = context.WithoutCancel(ctx)
	k := u.keeper()
	_, err = os.Lstat(u.Aside)
	switch {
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
	if _, err := os.Lstat(u.Admin); errors.Is(err, fs.ErrNotExist) { // all was deleted that could be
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
