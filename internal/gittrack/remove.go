package gittrack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// asideSuffix is added to the name of a folder while it is being removed.
const asideSuffix = ".bright-removing"

// Removal says which worktree and branch go.
type Removal struct {
	Worktree, Branch, Base string
	Name                   string // tells its copy apart from others
	Force                  bool   // also with work that is nowhere else, after a copy of it
}

// Remove removes a worktree and its branch. What is not committed or not merged is copied into
// the git store of the repo first, or without Force stops it.
//
// The folder is moved aside before the last look, so that nobody who knows it by name writes
// into it any more. A program that has it as its working folder follows the move. So only files
// that are still as they were copied are deleted, one by one, and what such a program writes
// after that stays on disk.
//
// An error that says that nothing is removed means that the worktree is as it was. After any
// other, Kept says how to get back what was copied.
func Remove(ctx context.Context, r Removal) (Kept, error) {
	var kept Kept
	k, err := openKeeper(ctx, r.Worktree, r.Branch, r.Base)
	if err != nil {
		return Kept{}, untouched(err, kept)
	}
	before, err := k.read(ctx)
	if err != nil {
		return Kept{}, untouched(err, kept)
	}
	if !r.Force {
		if err := k.refuse(before.what); err != nil {
			return Kept{}, err
		}
	}
	if kept, err = k.keep(ctx, before, r.Name); err != nil {
		return Kept{}, untouched(fmt.Errorf("no copy could be made: %w", err), kept)
	}
	// From here on it is finished or undone, also when the caller has gone.
	ctx = context.WithoutCancel(ctx)
	aside, err := k.moveAside(ctx)
	if err != nil {
		return Kept{}, untouched(err, kept)
	}
	if err = aside.same(ctx, before); err == nil {
		err = aside.unlink(ctx, before)
	}
	if err != nil {
		return Kept{}, untouched(errors.Join(err, aside.moveBack(ctx)), kept)
	}
	return aside.delete(ctx, before, kept)
}

// refuse is what stops a removal without force.
func (k keeper) refuse(u Unsaved) error {
	if u.Files > 0 {
		return fmt.Errorf("refusing to remove dirty worktree %s (files changed or new: %d; use force=true to override)", k.path, u.Files)
	}
	if u.Commits > 0 {
		return fmt.Errorf("refusing to remove %s with work that is not merged (commits not in %s: %d; use force=true to override)", k.path, k.base, u.Commits)
	}
	return nil
}

func untouched(err error, kept Kept) error {
	if kept.Ref != "" {
		return fmt.Errorf("nothing is removed: %w; what was copied is under %s", err, kept.Ref)
	}
	return fmt.Errorf("nothing is removed: %w", err)
}

// PutBack undoes a removal that was cut off, by a crash for example, after the folder was moved
// aside. It reports whether there was one.
func PutBack(ctx context.Context, worktree string) (bool, error) {
	if _, err := os.Lstat(worktree); err == nil || !missing(worktree) {
		return false, nil
	}
	aside := worktree + asideSuffix
	if _, err := os.Lstat(filepath.Join(aside, ".git")); err != nil {
		return false, nil
	}
	if err := os.Rename(aside, worktree); err != nil {
		return false, err
	}
	_, err := newGitDir(worktree).output(ctx, "", "worktree", "unlock", worktree)
	return true, err
}

// moveAside gives the folder another name. Git keeps its record of the worktree, locked, so
// that nobody else cleans that up while the folder is not where the record says.
func (k keeper) moveAside(ctx context.Context) (keeper, error) {
	to := k.path + asideSuffix
	if _, err := os.Lstat(to); err == nil {
		return k, fmt.Errorf("%s is in the way: look at what is in it, and move it", to)
	}
	reason := "Bright is removing it. Its folder is now " + to
	if _, err := k.git.output(ctx, "", "worktree", "lock", "--reason", reason, k.path); err != nil {
		return k, err
	}
	if err := os.Rename(k.path, to); err != nil {
		_, uerr := k.git.output(ctx, "", "worktree", "unlock", k.path)
		return k, errors.Join(err, uerr)
	}
	k.path, k.git = to, newGitDir(to)
	return k, nil
}

func (k keeper) moveBack(ctx context.Context) error {
	late, err := k.clear()
	if err != nil {
		return err
	}
	if err := os.Rename(k.path, k.home); err != nil {
		return fmt.Errorf("the folder is now %s and could not be put back: %w", k.path, err)
	}
	if _, err := newGitDir(k.home).output(ctx, "", "worktree", "unlock", k.home); err != nil {
		return err
	}
	if late != "" {
		return fmt.Errorf("a program made %s again meanwhile: what it wrote is in %s", k.home, late)
	}
	return nil
}

// clear makes room when a program made the folder again under its old name, and says where that
// is now.
func (k keeper) clear() (string, error) {
	if _, err := os.Lstat(k.home); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	for i := 1; ; i++ {
		to := fmt.Sprintf("%s.written-%d", k.home, i)
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			return to, os.Rename(k.home, to)
		}
	}
}

// same compares the folder, the index and the commits with what they were before the copy.
func (k keeper) same(ctx context.Context, before reading) error {
	now, err := k.look(ctx, false)
	if err != nil {
		return err
	}
	if path := before.disk.differs(now); path != "" {
		return fmt.Errorf("%s changed while the copy was made: is an agent at work there?", path)
	}
	return k.sameGit(ctx, before)
}

func (k keeper) sameGit(ctx context.Context, before reading) error {
	index, err := k.git.output(ctx, "", "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	tips, err := k.tips(ctx)
	if err != nil {
		return err
	}
	if index != before.staged || tips != before.tips {
		return errors.New("something was staged or committed while the copy was made: is an agent at work there?")
	}
	return nil
}

// unlink takes the .git file away, so that no git command works in the folder any more, and
// looks a last time whether one did.
func (k keeper) unlink(ctx context.Context, before reading) error {
	link := filepath.Join(k.path, ".git")
	text, err := os.ReadFile(link)
	if err != nil {
		return err
	}
	if err := os.Remove(link); err != nil {
		return err
	}
	k.git = newGitDir(k.repo, "GIT_DIR="+k.admin, "GIT_WORK_TREE="+k.path)
	if err := k.sameGit(ctx, before); err != nil {
		return errors.Join(err, os.WriteFile(link, text, 0o644))
	}
	return nil
}

// delete deletes what is still as it was copied, and then what git knows of the worktree.
func (k keeper) delete(ctx context.Context, before reading, kept Kept) (Kept, error) {
	before.disk.deleteFrom(k.path)
	left, err := removeEmpty(k.path)
	if err != nil {
		return kept, fmt.Errorf("the folder is now %s, and part of it is still there: %w", k.path, err)
	}
	late, err := k.clear()
	if err != nil {
		return kept, err
	}
	git := newGitDir(k.repo)
	_, _ = git.output(ctx, "", "worktree", "unlock", k.home)
	_, err = git.output(ctx, "", "worktree", "remove", "--force", k.home)
	if late != "" {
		err = errors.Join(err, os.Rename(late, k.home))
		kept.Notes = append(kept.Notes, "a program made "+k.home+" again meanwhile, and what it wrote is still there")
	}
	if len(left) > 0 {
		where := k.path
		if late == "" && os.Rename(k.path, k.home) == nil {
			where = k.home
		}
		kept.Notes = append(kept.Notes, fmt.Sprintf("still in %s, because a program wrote it at the last moment or it could not be deleted: %s", where, some(left)))
	}
	if err != nil {
		return kept, err
	}
	if before.tips.branch != "" {
		if now := k.commitOf(ctx, git, "refs/heads/"+k.branch); now != before.tips.branch {
			kept.Notes = append(kept.Notes, "the branch "+k.branch+" got new commits meanwhile, and is still there")
		} else if _, err := git.output(ctx, "", "branch", "-D", "--", k.branch); err != nil {
			kept.Notes = append(kept.Notes, "the branch "+k.branch+" is still there: "+err.Error())
		}
	}
	return kept, nil
}

func some(names []string) string {
	slices.Sort(names)
	if len(names) > 5 {
		return strings.Join(names[:5], ", ") + fmt.Sprintf(" and %d more", len(names)-5)
	}
	return strings.Join(names, ", ")
}

// remove also works in a folder that was made read only, as the Go module cache is.
func remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrPermission) && os.Chmod(filepath.Dir(path), 0o700) == nil {
		err = os.Remove(path)
	}
	return err
}

func removeAll(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(at string, d fs.DirEntry, _ error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(at, 0o700)
		}
		return nil
	})
	_ = os.Chmod(filepath.Dir(filepath.Clean(path)), 0o700)
	return os.RemoveAll(path)
}

// removeEmpty removes the folders that are empty now, and names the files that are left.
func removeEmpty(top string) (left []string, err error) {
	var dirs []string
	err = filepath.WalkDir(top, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, at)
			return nil
		}
		rel, err := filepath.Rel(top, at)
		left = append(left, rel)
		return err
	})
	for _, dir := range slices.Backward(dirs) {
		_ = remove(dir)
	}
	if _, serr := os.Lstat(top); err == nil && serr == nil && len(left) == 0 {
		left = []string{"empty folders"}
	}
	return left, err
}
