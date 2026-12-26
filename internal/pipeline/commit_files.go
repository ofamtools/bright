package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// commitLockWait is how long a commit waits for that of another run in the same worktree. Hooks
// can run tests, so that takes a while.
const commitLockWait = 15 * time.Minute

// lockCommits lets one commit at a time work in a worktree, also between programs. The lock goes
// with the program that has it.
func lockCommits(ctx context.Context, gitDir string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(gitDir, "bright-commit.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("commitAfterStep: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, commitLockWait)
	defer cancel()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			break
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("commitAfterStep: another run is still committing in this worktree: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	f.Close()
	return nil, fmt.Errorf("commitAfterStep: %w", err)
}

// stepCommit makes one commit of exactly these files. It prepares it in a copy of the index, so
// that whatever goes wrong, nothing is staged that was not before.
type stepCommit struct {
	runner      GitRunner
	top, gitDir string
	files       []string
}

// make returns the files that are in the commit: none when there was nothing to commit.
func (c stepCommit) make(ctx context.Context, states map[string]string, msg string) (in, notes []string, err error) {
	if err := c.settled(); err != nil {
		return nil, nil, err
	}
	tmp, err := os.MkdirTemp("", "bright-step-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(tmp)
	var gone, there []string
	hidden := false
	for _, path := range c.files {
		if states[path] != "" {
			there = append(there, path)
			continue
		}
		gone = append(gone, path)
		// Git cannot see by itself that this one is to go.
		if info, err := os.Lstat(filepath.Join(c.top, path)); err == nil && !info.IsDir() {
			hidden = true
		}
	}
	old := c.head(ctx)
	index := withIndex(ctx, filepath.Join(tmp, "index"))
	if err := c.stage(index, tmp, gone, there, old, hidden); err != nil {
		return nil, nil, err
	}
	var out string
	if hidden {
		if c.head(ctx) != old {
			return nil, nil, errors.New("commitAfterStep: somebody else committed at the same moment: start the run again")
		}
		out, err = c.runner(index, c.top, "commit", "-m", msg)
	} else {
		// Git reads the last commit and these files itself. --only leaves out what others staged.
		out, err = c.git(index, tmp, c.files, "commit", "--only", "-m", msg)
	}
	// Whatever the caller wants now, what was begun is brought to an end.
	ctx = context.WithoutCancel(ctx)
	if err != nil && (c.head(ctx) == old || !c.isOurs(ctx, old, msg)) {
		if empty, eerr := c.nothing(ctx, tmp, gone, there, old); eerr == nil && empty {
			return nil, nil, nil
		}
		return nil, nil, gitTrouble("commit", out, err)
	}
	list, err := c.runner(ctx, c.top, "diff-tree", "--root", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", "HEAD")
	if err != nil {
		return nil, nil, gitTrouble("diff-tree", list, err)
	}
	var extra []string
	for path := range strings.SplitSeq(list, "\x00") {
		if path == "" {
			continue
		}
		in = append(in, path)
		if !slices.Contains(c.files, path) {
			extra = append(extra, path)
		}
	}
	if len(extra) > 0 {
		notes = append(notes, "A hook of the repo put more into the commit of this step: "+someFiles(extra)+".")
	}
	if err := c.unstage(ctx, tmp, append(slices.Clone(c.files), extra...)); err != nil {
		notes = append(notes, "The commit is made, but git still has older text of its files staged. Run git reset in "+c.top+". "+err.Error())
	}
	return in, notes, nil
}

// settled refuses while git is in the middle of something: a commit would become part of it.
func (c stepCommit) settled() error {
	for _, open := range [][3]string{
		{"MERGE_HEAD", "a merge", "git merge --abort"}, {"CHERRY_PICK_HEAD", "a cherry-pick", "git cherry-pick --abort"},
		{"REVERT_HEAD", "a revert", "git revert --abort"}, {"rebase-merge", "a rebase", "git rebase --abort"}, {"rebase-apply", "a rebase", "git rebase --abort"},
	} {
		if _, err := os.Lstat(filepath.Join(c.gitDir, open[0])); err == nil {
			return fmt.Errorf("commitAfterStep: %s is not finished in %s. Finish it, or stop it with %s, and start the run again", open[1], c.top, open[2])
		}
	}
	return nil
}

func (c stepCommit) head(ctx context.Context) string {
	out, err := c.runner(ctx, c.top, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return "" // no commit yet
	}
	return strings.TrimSpace(out)
}

// isOurs tells whether a commit that ended with an error was made after all.
func (c stepCommit) isOurs(ctx context.Context, old, msg string) bool {
	out, err := c.runner(ctx, c.top, "log", "-1", "--format=%P%n%s", "HEAD")
	return err == nil && strings.TrimSpace(out) == strings.TrimSpace(old+"\n"+msg)
}

// stage fills the copy of the index. Whole means that it is the last commit with only the files
// changed; otherwise it has what others staged too.
func (c stepCommit) stage(ctx context.Context, tmp string, gone, there []string, head string, whole bool) error {
	data, err := os.ReadFile(filepath.Join(c.gitDir, "index"))
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, "index"), data, 0o600)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if whole {
		from := []string{"read-tree", "--reset", "HEAD"}
		if head == "" {
			from = []string{"read-tree", "--empty"}
		}
		if out, err := c.runner(ctx, c.top, from...); err != nil {
			return gitTrouble("read-tree", out, err)
		}
		if len(gone) > 0 {
			if out, err := c.git(ctx, tmp, gone, "rm", "--cached", "--force", "--quiet", "--ignore-unmatch"); err != nil {
				return gitTrouble("rm", out, err)
			}
		}
	}
	if len(there) > 0 {
		if out, err := c.git(ctx, tmp, there, "add", "--force"); err != nil {
			return gitTrouble("add", out, err)
		}
	}
	return nil
}

// nothing reports whether the files are as in the last commit.
func (c stepCommit) nothing(ctx context.Context, tmp string, gone, there []string, head string) (bool, error) {
	ctx = withIndex(ctx, filepath.Join(tmp, "index"))
	var still []string // a hook can have removed one
	for _, path := range there {
		if _, err := os.Lstat(filepath.Join(c.top, path)); err == nil {
			still = append(still, path)
		} else {
			gone = append(gone, path)
		}
	}
	if err := c.stage(ctx, tmp, gone, still, head, true); err != nil {
		return false, err
	}
	out, err := c.runner(ctx, c.top, "diff", "--cached", "--name-only", "-z")
	return strings.Trim(out, "\x00\n ") == "", err
}

// unstage brings the real index to the last commit for these files. A hook can have changed them,
// and the older text would undo that with the next commit.
func (c stepCommit) unstage(ctx context.Context, tmp string, files []string) error {
	for try := 0; ; try++ {
		out, err := c.git(ctx, tmp, files, "reset", "--quiet")
		if err == nil {
			return nil
		}
		if try == 20 || !strings.Contains(out, "index.lock") {
			return gitTrouble("reset", out, err)
		}
		time.Sleep(100 * time.Millisecond) // another git is at work
	}
}

// git runs a command on exactly these files. They go in a file: there can be thousands.
func (c stepCommit) git(ctx context.Context, tmp string, files []string, args ...string) (string, error) {
	var list strings.Builder
	for _, path := range slices.Sorted(slices.Values(files)) {
		list.WriteString(":(top,literal)" + path + "\x00")
	}
	name := filepath.Join(tmp, "files")
	if err := os.WriteFile(name, []byte(list.String()), 0o600); err != nil {
		return "", err
	}
	return c.runner(ctx, c.top, append(args, "--pathspec-from-file="+name, "--pathspec-file-nul")...)
}
