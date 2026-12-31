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
	f, err := os.OpenFile(filepath.Join(gitDir, "mabuchii-commit.lock"), os.O_CREATE|os.O_RDWR, 0o600)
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

// make returns the files that are in the commit: none when there was nothing to commit. notes are
// of files that were not to be in it, or that it left in a state that somebody has to know.
func (c stepCommit) make(ctx context.Context, states map[string]string, msg string) (in, notes []string, err error) {
	if err := c.settled(); err != nil {
		return nil, nil, err
	}
	tmp, err := os.MkdirTemp("", "mabuchii-step-")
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
		// Something else has the name now: a renamed file where upper and lower case are one, or a
		// folder. Git cannot see by itself that this one is to go, and commit --only fails.
		if _, err := os.Lstat(filepath.Join(c.top, path)); err == nil {
			hidden = true
		}
	}
	old := c.head(ctx)
	index := withIndex(ctx, filepath.Join(tmp, "index"))
	if err := c.stage(index, tmp, gone, there, old, hidden); err != nil {
		return nil, nil, err
	}
	last, err := c.tree(ctx, old)
	if err != nil {
		return nil, nil, err
	}
	staged, err := c.staged(ctx)
	if err != nil {
		return nil, nil, err
	}
	prepared, err := c.staged(index)
	if err != nil {
		return nil, nil, err
	}
	disk := map[string]string{}
	for _, path := range there {
		disk[path] = prepared[path]
	}
	var only []string
	if c.files, only = onlyStaged(c.files, disk, staged, last); len(only) > 0 {
		notes = append(notes, "Not in the commit of this step, because their changes are staged and not on disk: "+someFiles(only)+". They stay staged.")
		isOnly := func(path string) bool { return slices.Contains(only, path) }
		there, gone = slices.DeleteFunc(there, isOnly), slices.DeleteFunc(gone, isOnly)
	}
	if len(c.files) == 0 {
		return nil, notes, nil
	}
	open := openCommit{Top: c.top, Old: old, Message: msg, Files: c.files, Index: map[string]string{}, Temp: tmp, Began: time.Now()}
	for path, entry := range staged {
		if entry != last[path] {
			open.Index[path] = entry
		}
	}
	for path := range last {
		if _, still := staged[path]; !still {
			open.Index[path] = ""
		}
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
	in, stays, err := c.tidy(ctx, tmp, open, made)
	notes = append(notes, stays...)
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

// openCommit is what is needed to finish a commit that Mabuchii did not see the end of. Git goes
// on without it, and would leave the older text of the files staged.
type openCommit struct {
	Top     string            `json:"top"`
	Old     string            `json:"old"` // the commit before it, empty when there is none
	Message string            `json:"message"`
	Files   []string          `json:"files"`
	Index   map[string]string `json:"index"` // all that was staged, "" for a file that was to go
	Temp    string            `json:"temp"`
	Began   time.Time         `json:"began"`
	Process int               `json:"process"` // 0 until git runs
}

func (c stepCommit) place() commitPlace { return commitPlace{Top: c.top, GitDir: c.gitDir} }

func (c stepCommit) note() string { return filepath.Join(c.gitDir, "mabuchii-commit.json") }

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

// finishEarlier does what was left undone when Mabuchii stopped during a commit here. It needs the
// lock. notes say what somebody has to know of it. While the index is not free it leaves all as
// it is, and the commit stays noted.
func (c stepCommit) finishEarlier(ctx context.Context) (notes []string, err error) {
	raw, err := os.ReadFile(c.note())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var open openCommit
	if err == nil {
		err = json.Unmarshal(raw, &open)
	}
	if err != nil {
		return nil, fmt.Errorf("commitAfterStep: %s cannot be read: %w", c.note(), err)
	}
	limit := time.Now().Add(commitLockWait)
	for isRunning(open) {
		if ctx.Err() != nil || time.Now().After(limit) {
			return nil, fmt.Errorf("commitAfterStep: git is still committing for an earlier run in %s", c.top)
		}
		time.Sleep(50 * time.Millisecond)
	}
	made := c.made(ctx, open, true)
	if made == "" {
		made = c.made(ctx, open, false)
	}
	if err := ctx.Err(); err != nil {
		return nil, err // git was stopped, so that it found nothing says nothing
	}
	if made == "" && open.Process == 0 && time.Since(open.Began) < commitLockWait {
		return nil, nil // Mabuchii stopped before it knew the process, so git can be at work unseen
	}
	if c.free(ctx) != nil {
		return nil, nil
	}
	if made == "" {
		notes = []string{"Git did not make that commit in " + c.top + ", so its changes are still on disk, not committed: " + someFiles(open.Files) + "."}
	} else {
		tmp, err := os.MkdirTemp("", "mabuchii-step-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		in, stays, err := c.tidy(ctx, tmp, open, made)
		if err != nil {
			return nil, err
		}
		notes = append([]string{fmt.Sprintf("Git made that commit in %s without Mabuchii: %s, with %s.", c.top, made[:min(len(made), 10)], someFiles(in))}, stays...)
	}
	if strings.HasPrefix(filepath.Base(open.Temp), "mabuchii-step-") {
		_ = os.RemoveAll(open.Temp)
	}
	return notes, c.close()
}

// isRunning reports whether git is still at work on a commit.
func isRunning(open openCommit) bool {
	which, in := []string{"-A"}, " -C "+open.Top+" "
	if pid := open.Process; pid > 0 {
		// After an upgrade it is still a child of this process, and nobody else asks how it ended.
		var status syscall.WaitStatus
		if got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil); err == nil && got == pid {
			return false
		}
		which, in = []string{"-p", strconv.Itoa(pid)}, " "
	}
	ps := exec.Command("ps", append(which, "-ww", "-o", "comm=", "-o", "args=")...)
	ps.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	out, _ := ps.Output()
	for line := range strings.Lines(string(out)) {
		// The program counts, not its words: a shell can have the same words, and another program
		// the same number.
		program, args, _ := strings.Cut(strings.TrimSpace(line), " ")
		// Settings can stand between the folder and the command: git -C top -c key=value commit.
		if _, rest, ok := strings.Cut(args, in); filepath.Base(program) == "git" && ok && strings.Contains(" "+rest, " commit ") {
			return true
		}
	}
	return false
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

// tidy brings the index to the commit for the files that are in it, and returns those. Without a
// commit nothing is unstaged. What others staged stays, and the notes name what the next commit
// would put back. So does old text that is on disk too: somebody brought it back.
func (c stepCommit) tidy(ctx context.Context, tmp string, open openCommit, made string) (in, notes []string, err error) {
	before, err := c.tree(ctx, open.Old)
	if err != nil {
		return nil, nil, err
	}
	files, committed := open.Files, before
	if made != "" {
		if committed, err = c.changes(ctx, made); err != nil {
			return nil, nil, err
		}
		in = slices.Sorted(maps.Keys(committed))
		files = in
	}
	now, err := c.staged(ctx)
	if err != nil {
		return in, nil, err
	}
	out, err := c.runner(ctx, c.top, "diff", "--name-only", "--no-renames", "--no-ext-diff", "--ignore-submodules=dirty", "-z")
	if err != nil {
		return in, nil, gitTrouble("diff", out, err)
	}
	differs := map[string]bool{} // on disk from the index
	for path := range strings.SplitSeq(out, "\x00") {
		differs[path] = true
	}
	var undo, stays []string
	for _, path := range files {
		was, staged := open.Index[path]
		if !staged {
			was = before[path]
		}
		if now[path] == "" { // git diff does not know a file that is not in the index
			_, err := os.Lstat(filepath.Join(c.top, path))
			differs[path] = err == nil
		}
		switch {
		case made != "" && now[path] == was && differs[path] && (!staged || slices.Contains(open.Files, path)):
			undo = append(undo, path)
		case now[path] != committed[path]:
			stays = append(stays, path)
		}
	}
	if len(undo) > 0 {
		if err := c.unstage(ctx, tmp, undo); err != nil {
			return in, nil, err
		}
	}
	if len(stays) > 0 {
		notes = append(notes, "Other text than in the last commit stays staged in "+c.top+", and the next commit there puts it back: "+someFiles(stays)+". To see it: git diff --cached. To take it out: git reset.")
	}
	return in, notes, nil
}

// changes is what a commit made of each file that is in it, as mode and hash.
func (c stepCommit) changes(ctx context.Context, commit string) (map[string]string, error) {
	list, err := c.runner(ctx, c.top, "diff-tree", "--root", "--no-commit-id", "--raw", "--no-abbrev", "--no-renames", "-r", "-z", commit)
	if err != nil {
		return nil, gitTrouble("diff-tree", list, err)
	}
	out := map[string]string{}
	fields := strings.Split(list, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if f := strings.Fields(fields[i]); len(f) == 5 {
			out[fields[i+1]] = ""
			if f[4] != "D" {
				out[fields[i+1]] = f[1] + " " + f[3]
			}
		}
	}
	return out, nil
}

// staged is what the index has of all files.
func (c stepCommit) staged(ctx context.Context) (map[string]string, error) {
	out, err := c.runner(ctx, c.top, "ls-files", "-s", "-z", "--full-name", ":/")
	if err != nil {
		return nil, gitTrouble("ls-files", out, err)
	}
	return entries(out), nil
}

// tree is what a commit has of all files. Without a commit that is nothing.
func (c stepCommit) tree(ctx context.Context, commit string) (map[string]string, error) {
	if commit == "" {
		return nil, nil
	}
	out, err := c.runner(ctx, c.top, "ls-tree", "-r", "-z", "--full-tree", commit)
	if err != nil {
		return nil, gitTrouble("ls-tree", out, err)
	}
	return entries(out), nil
}

// entries reads mode and hash of files from a list of git, by path.
func entries(list string) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(list, "\x00") {
		meta, path, ok := strings.Cut(line, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 {
			if f[1] == "blob" || f[1] == "commit" { // from ls-tree
				f[1] = f[2]
			}
			out[path] = f[0] + " " + f[1]
		}
	}
	return out
}

// onlyStaged takes out the files that are on disk as in the last commit. Their change is in the
// index alone, so there is nothing of them to commit, and to unstage them would throw it away.
func onlyStaged(files []string, disk, index, last map[string]string) (rest, only []string) {
	for _, path := range files {
		text, there := disk[path]
		if there && text != "" && text == last[path] || !there && index[path] != "" && last[path] == "" {
			only = append(only, path)
		} else {
			rest = append(rest, path)
		}
	}
	return rest, only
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
	if what, stop := c.underWay(); what != "" {
		return fmt.Errorf("commitAfterStep: %s is not finished in %s. Finish it, or stop it with %s, and start the run again", what, c.top, stop)
	}
	return nil
}

// underWay is what git is in the middle of, and the command that stops it.
func (c stepCommit) underWay() (what, stop string) {
	for _, open := range [][3]string{
		{"MERGE_HEAD", "a merge", "git merge --abort"}, {"CHERRY_PICK_HEAD", "a cherry-pick", "git cherry-pick --abort"},
		{"REVERT_HEAD", "a revert", "git revert --abort"}, {"rebase-merge", "a rebase", "git rebase --abort"}, {"rebase-apply", "a rebase", "git rebase --abort"},
	} {
		if _, err := os.Lstat(filepath.Join(c.gitDir, open[0])); err == nil {
			return open[1], open[2]
		}
	}
	return "", ""
}

// free refuses while the index is of use to somebody else: git is in the middle of something, or
// there is a conflict, as after git stash pop.
func (c stepCommit) free(ctx context.Context) error {
	what, _ := c.underWay()
	if what == "" {
		out, err := c.runner(ctx, c.top, "ls-files", "--unmerged", "-z", ":/")
		if err != nil {
			return gitTrouble("ls-files", out, err)
		}
		if out != "" {
			what = "a merge conflict"
		}
	}
	if what != "" {
		return fmt.Errorf("%s is not finished there", what)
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
