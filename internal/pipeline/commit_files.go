package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
	open := openCommit{Old: old, Message: msg, Files: c.files, Temp: tmp}
	if open.Index, err = c.staged(ctx, c.files); err != nil {
		return nil, nil, err
	}
	if err := c.save(open); err != nil {
		return nil, nil, err
	}
	var serr error
	index = whenStarted(index, func(pid int) {
		open.Process = pid
		serr = c.save(open)
	})
	var out string
	if hidden {
		if c.head(ctx) != old {
			return nil, nil, errors.Join(errors.New("commitAfterStep: somebody else committed at the same moment: start the run again"), c.close())
		}
		out, err = c.runner(index, c.top, "commit", "-m", msg)
	} else {
		// Git reads the last commit and these files itself. --only leaves out what others staged.
		out, err = c.git(index, tmp, c.files, "commit", "--only", "-m", msg)
	}
	// Whatever the caller wants now, what was begun is brought to an end.
	ctx = context.WithoutCancel(ctx)
	made := ""
	if err != nil {
		if made = c.made(ctx, open, true); made == "" {
			empty, eerr := c.nothing(ctx, tmp, gone, there, old)
			if eerr != nil || !empty {
				return nil, nil, errors.Join(gitTrouble("commit", out, err), serr, c.close())
			}
		}
	} else {
		made = c.head(ctx)
	}
	in, err = c.tidy(ctx, tmp, open, made, true)
	if err != nil {
		// It stays noted, so the next step here tries it again.
		notes = append(notes, "Git still has older text of files of this step staged in "+c.top+", so a commit there would undo them. To put that right: git reset. "+err.Error())
	} else if err := c.close(); err != nil {
		return in, notes, err
	}
	var extra []string
	for _, path := range in {
		if !slices.Contains(c.files, path) {
			extra = append(extra, path)
		}
	}
	if len(extra) > 0 {
		notes = append(notes, "A hook of the repo put more into the commit of this step: "+someFiles(extra)+".")
	}
	return in, notes, nil
}

// openCommit is what is needed to finish a commit that Bright did not see the end of. Git goes
// on without it, and would leave the older text of the files staged.
type openCommit struct {
	Old     string            `json:"old"` // the commit before it, empty when there is none
	Message string            `json:"message"`
	Files   []string          `json:"files"`
	Index   map[string]string `json:"index"` // what was staged of them
	Temp    string            `json:"temp"`
	Process int               `json:"process"`
}

func (c stepCommit) note() string { return filepath.Join(c.gitDir, "bright-commit.json") }

func (c stepCommit) isOpen() bool {
	_, err := os.Lstat(c.note())
	return err == nil
}

func (c stepCommit) save(open openCommit) error {
	raw, err := json.Marshal(open)
	if err != nil {
		return err
	}
	if err := os.WriteFile(c.note()+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(c.note()+".new", c.note())
}

func (c stepCommit) close() error {
	if err := os.Remove(c.note()); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// finishEarlier does what was left undone when Bright stopped during a commit here. It needs the
// lock.
func (c stepCommit) finishEarlier(ctx context.Context) error {
	raw, err := os.ReadFile(c.note())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var open openCommit
	if err == nil {
		err = json.Unmarshal(raw, &open)
	}
	if err != nil {
		return fmt.Errorf("commitAfterStep: %s cannot be read: %w", c.note(), err)
	}
	limit := time.Now().Add(commitLockWait)
	for isRunning(open.Process) {
		if ctx.Err() != nil || time.Now().After(limit) {
			return fmt.Errorf("commitAfterStep: git is still committing for an earlier run in %s (process %d)", c.top, open.Process)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if strings.HasPrefix(filepath.Base(open.Temp), "bright-step-") {
		_ = os.RemoveAll(open.Temp)
	}
	made := c.made(ctx, open, true)
	sure := made != ""
	if made == "" {
		made = c.made(ctx, open, false)
	}
	if made != "" {
		tmp, err := os.MkdirTemp("", "bright-step-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		if _, err := c.tidy(ctx, tmp, open, made, sure); err != nil {
			return err
		}
	}
	return c.close()
}

func isRunning(pid int) bool {
	if pid <= 0 {
		return false
	}
	// After an upgrade it is still a child of this process, and nobody else asks how it ended.
	var status syscall.WaitStatus
	if got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil); err == nil && got == pid {
		return false
	}
	// Another program can have got the number since.
	args, err := exec.Command("ps", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && strings.Contains(string(args), " commit ")
}

// made finds the commit that was begun, if it was made: git can say that it failed after that.
// A hook can change the message, so without named the next commit after the old one is taken.
func (c stepCommit) made(ctx context.Context, open openCommit, named bool) string {
	args := []string{"log", "--format=%H %P%x09%s", "HEAD"}
	if open.Old != "" {
		args = append(args, "^"+open.Old)
	}
	out, err := c.runner(ctx, c.top, args...)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(out) {
		commits, subject, _ := strings.Cut(strings.TrimSpace(line), "\t")
		hash, parent, _ := strings.Cut(commits, " ")
		if parent == open.Old && (subject == open.Message || !named) {
			return hash
		}
	}
	return ""
}

// tidy brings the index to the last commit for the files of a commit, and returns those. Without
// a commit the files are as in the last one already. What somebody staged since stays. When it is
// not sure that the commit is the one of the step, only files that are in it are looked at.
func (c stepCommit) tidy(ctx context.Context, tmp string, open openCommit, made string, sure bool) (in []string, err error) {
	if made != "" {
		list, err := c.runner(ctx, c.top, "diff-tree", "--root", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", made)
		if err != nil {
			return nil, gitTrouble("diff-tree", list, err)
		}
		in = slices.DeleteFunc(strings.Split(list, "\x00"), func(path string) bool { return path == "" })
	}
	was := maps.Clone(open.Index)
	var extra []string
	for _, path := range in {
		if !slices.Contains(open.Files, path) {
			extra = append(extra, path)
		}
	}
	if len(extra) > 0 && open.Old != "" {
		out, err := c.runner(ctx, c.top, "ls-tree", "-r", "-z", open.Old)
		if err != nil {
			return in, gitTrouble("ls-tree", out, err)
		}
		maps.Copy(was, entries(out, extra))
	}
	all := append(slices.Clone(open.Files), extra...)
	now, err := c.staged(ctx, all)
	if err != nil {
		return in, err
	}
	all = slices.DeleteFunc(all, func(path string) bool {
		return now[path] != was[path] || !sure && !slices.Contains(in, path)
	})
	if len(all) == 0 {
		return in, nil
	}
	return in, c.unstage(ctx, tmp, all)
}

// staged is what the index has of these files.
func (c stepCommit) staged(ctx context.Context, files []string) (map[string]string, error) {
	out, err := c.runner(ctx, c.top, "ls-files", "-s", "-z", "--full-name", ":/")
	if err != nil {
		return nil, gitTrouble("ls-files", out, err)
	}
	return entries(out, files), nil
}

// entries reads mode and hash of these files from a list of git, by path.
func entries(list string, files []string) map[string]string {
	wanted := map[string]bool{}
	for _, path := range files {
		wanted[path] = true
	}
	out := map[string]string{}
	for line := range strings.SplitSeq(list, "\x00") {
		meta, path, ok := strings.Cut(line, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && wanted[path] {
			if f[1] == "blob" || f[1] == "commit" { // from ls-tree
				f[1] = f[2]
			}
			out[path] = f[0] + " " + f[1]
		}
	}
	return out
}

// lostOne reports whether a file that was there is gone.
func (c stepCommit) lostOne(states map[string]string) bool {
	return slices.ContainsFunc(c.files, func(path string) bool {
		_, err := os.Lstat(filepath.Join(c.top, path))
		return states[path] != "" && err != nil
	})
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
