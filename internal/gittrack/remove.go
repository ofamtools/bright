package gittrack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// AsideSuffix is added to the name of a folder while it is being removed.
const AsideSuffix = ".mabuchii-removing"

// lockReason begins the reason of the lock that git's record of a worktree has meanwhile.
const lockReason = "Mabuchii is removing it"

// Removal says which worktree and branch go.
type Removal struct {
	Worktree, Branch, Base string
	Name                   string // tells its copy apart from others
	Force                  bool   // also with work that is nowhere else, after a copy of it

	// IgnoredTo is a folder for a copy of what git ignores and nothing can make again. Without it
	// that goes with the worktree, and is only counted.
	IgnoredTo string

	// Save is called after the copy and before the first change. When it fails, nothing changes.
	Save func(Unfinished) error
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
	ignored, err := k.copyIgnored(ctx, before.disk, r.IgnoredTo, r.Name)
	if err != nil {
		return Kept{}, untouched(err, kept)
	}
	kept = ignored.into(kept)
	if r.Save != nil {
		if err := r.Save(k.unfinished(before, kept)); err != nil {
			ignored.drop()
			return Kept{}, untouched(err, kept)
		}
	}
	// From here on it is finished or undone, also when the caller has gone.
	ctx = context.WithoutCancel(ctx)
	aside, err := k.moveAside(ctx)
	if err != nil {
		ignored.drop()
		return Kept{}, untouched(err, kept)
	}
	if err = errors.Join(aside.same(ctx, before), aside.hasStill(ctx, ignored)); err == nil {
		err = aside.unlink(ctx, before)
	}
	if err != nil {
		ignored.drop()
		return Kept{}, untouched(errors.Join(err, aside.moveBack(ctx)), kept)
	}
	return aside.delete(ctx, before.disk, before.tips.branch, kept)
}

// refuse is what stops a removal without force.
func (k keeper) refuse(u Unsaved) error {
	if u.Files > 0 {
		return fmt.Errorf("refusing to remove dirty worktree %s (files changed or new: %d; use force=true to override)", k.path, u.Files)
	}
	if u.Commits > 0 {
		return fmt.Errorf("refusing to remove %s with work that is not merged (commits not in %s: %d; use force=true to override)", k.path, k.base, u.Commits)
	}
	if len(u.Repos) > 0 {
		return fmt.Errorf("refusing to remove %s: in folders that git ignores are git repos of their own, and their commits would be lost: %s (use force=true to override)", k.path, some(u.Repos))
	}
	return nil
}

func untouched(err error, kept Kept) error {
	if kept.Ref != "" {
		return fmt.Errorf("nothing is removed: %w; what was copied is under %s", err, kept.Ref)
	}
	return fmt.Errorf("nothing is removed: %w", err)
}

// lock is the reason why git's record of the worktree is locked, if it is.
func (k keeper) lock() (reason string, locked bool) {
	text, err := os.ReadFile(filepath.Join(k.admin, "locked"))
	return strings.TrimSpace(string(text)), err == nil
}

// unlock takes only the lock of Mabuchii away.
func (k keeper) unlock(ctx context.Context) error {
	if reason, locked := k.lock(); !locked || !strings.HasPrefix(reason, lockReason) {
		return nil
	}
	_, err := newGitDir(k.repo).output(ctx, "", "worktree", "unlock", k.home)
	if _, locked := k.lock(); !locked {
		return nil // a git of a Mabuchii that was killed can have been faster
	}
	return err
}

// moveAside gives the folder another name. Git keeps its record of the worktree, locked, so
// that nobody else cleans that up while the folder is not where the record says.
func (k keeper) moveAside(ctx context.Context) (keeper, error) {
	to := k.home + AsideSuffix
	if err := k.unlock(ctx); err != nil { // left by a removal that was cut off
		return k, err
	}
	if _, err := k.git.output(ctx, "", "worktree", "lock", "--reason", lockReason+". Its folder is "+k.home+" or "+to, k.home); err != nil {
		return k, err
	}
	if _, err := os.Lstat(to); err == nil {
		return k, errors.Join(fmt.Errorf("%s is in the way: look at what is in it, and move it", to), k.unlock(ctx))
	}
	if err := os.Rename(k.path, to); err != nil {
		return k, errors.Join(err, k.unlock(ctx))
	}
	k.path, k.git = to, newGitDir(to)
	return k, nil
}

func (k keeper) moveBack(ctx context.Context) error {
	late, err := k.clear()
	if err != nil {
		return fmt.Errorf("the folder is now %s and could not be put back: %w", k.path, err)
	}
	if late != "" {
		late = fmt.Sprintf("a program made %s again meanwhile: what it wrote is in %s", k.home, late)
	}
	if err := os.Rename(k.path, k.home); err != nil {
		err = fmt.Errorf("the folder is now %s and could not be put back: %w", k.path, err)
		if late != "" {
			err = fmt.Errorf("%w; %s", err, late)
		}
		return err
	}
	err = k.unlock(ctx)
	if late != "" {
		err = errors.Join(err, errors.New(late))
	}
	return err
}

// clear makes room when a program made the folder again under its old name, and says where that
// is now. It never moves the worktree itself.
func (k keeper) clear() (string, error) {
	if _, err := os.Lstat(k.home); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if k.isIn(k.home) {
		return "", fmt.Errorf("%s is there already", k.home)
	}
	for i := 1; ; i++ {
		to := fmt.Sprintf("%s.written-%d", k.home, i)
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			return to, os.Rename(k.home, to)
		}
	}
}

// isIn reports whether a folder has the .git file of this worktree.
func (k keeper) isIn(folder string) bool {
	text, err := os.ReadFile(filepath.Join(folder, ".git"))
	to, ok := strings.CutPrefix(strings.TrimSpace(string(text)), "gitdir:")
	if err != nil || !ok {
		return false
	}
	if to = strings.TrimSpace(to); !filepath.IsAbs(to) {
		to = filepath.Join(folder, to)
	}
	return canonical(to) == canonical(k.admin) || sameFolder(to, k.admin)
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

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// delete deletes what is still as it was copied, and then what git knows of the worktree.
func (k keeper) delete(ctx context.Context, disk snapshot, branch string, kept Kept) (Kept, error) {
	disk.deleteFrom(k.path)
	left, err := removeEmpty(k.path)
	if err != nil {
		return kept, fmt.Errorf("the folder is now %s, and part of it is still there: %w", k.path, err)
	}
	git := newGitDir(k.repo)
	_, err = os.Lstat(k.home)
	again := err == nil
	if _, err := os.Lstat(k.admin); err == nil && !k.isOurs() {
		kept.Notes = append(kept.Notes, "another worktree has the place of this one in git now. Its record "+k.admin+" and the branch "+k.branch+" are left alone")
		branch = ""
	} else if err := k.forget(ctx, again); err != nil {
		return kept, err
	}
	if again {
		kept.Notes = append(kept.Notes, "there are still files in "+k.home+", which a program wrote at the last moment")
	}
	if len(left) > 0 {
		where := k.path
		if !again && os.Rename(k.path, k.home) == nil {
			where = k.home
		}
		kept.Notes = append(kept.Notes, fmt.Sprintf("still in %s, because a program wrote it at the last moment or it could not be deleted: %s", where, some(left)))
	}
	if branch != "" {
		switch now := k.commitOf(ctx, git, "refs/heads/"+k.branch); now {
		case "": // gone already
		case branch:
			if _, err := git.output(ctx, "", "branch", "-D", "--", k.branch); err != nil {
				kept.Notes = append(kept.Notes, "the branch "+k.branch+" is still there: "+err.Error())
			}
		default:
			kept.Notes = append(kept.Notes, "the branch "+k.branch+" got new commits meanwhile, and is still there")
		}
	}
	return kept, nil
}

// isOurs reports whether git's record is still that of the worktree which is being removed. Git
// can have given its name to another one, and somebody can have made a new one in its place.
func (k keeper) isOurs() bool { return k.names(k.home) && !k.isIn(k.home) }

// names reports whether git's record is of a worktree in this folder.
func (k keeper) names(folder string) bool {
	text, err := os.ReadFile(filepath.Join(k.admin, "gitdir"))
	if err != nil || filepath.Base(filepath.Dir(k.admin)) != "worktrees" {
		return false
	}
	known := filepath.Dir(strings.TrimSpace(string(text)))
	if !filepath.IsAbs(known) {
		known = filepath.Join(k.admin, known)
	}
	return canonical(known) == canonical(folder) || sameFolder(known, folder)
}

// forget deletes what git knows of the worktree. With another folder in its place git would
// delete that too, so then it is done here.
func (k keeper) forget(ctx context.Context, again bool) error {
	if _, err := os.Lstat(k.admin); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if again {
		return os.RemoveAll(k.admin)
	}
	// Twice, because it is locked.
	_, err := newGitDir(k.repo).output(ctx, "", "worktree", "remove", "--force", "--force", k.home)
	if _, serr := os.Lstat(k.admin); errors.Is(serr, fs.ErrNotExist) {
		return nil // here too another git can have been faster
	}
	return err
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
		if at == top && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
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
