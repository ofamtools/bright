package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"bright/internal/domain"
	"bright/internal/store"
)

// uncommitted are the files of a worktree that are changed and not committed, at one moment.
type uncommitted struct {
	files map[string]string // by path from the top: what is on disk, or "" for a file that is gone
	repos []string          // git repos inside this one, which no commit takes
}

// readUncommitted asks git which files are changed, and reads them. The branch line that it asks
// for too keeps the first entry whole, whatever the runner trims.
func readUncommitted(ctx context.Context, top string, runner GitRunner) (uncommitted, error) {
	u := uncommitted{files: map[string]string{}}
	out, err := runner(ctx, top, "status", "--porcelain", "--branch", "-z", "--no-renames", "--untracked-files=all", "--ignore-submodules=dirty")
	if err != nil {
		return u, gitTrouble("status", out, err)
	}
	for entry := range strings.SplitSeq(out, "\x00") {
		if len(entry) < 4 || strings.HasPrefix(entry, "## ") {
			continue
		}
		state, path := entry[:2], entry[3:]
		switch {
		case strings.Contains(state, "U"), state == "AA", state == "DD":
			return u, fmt.Errorf("commitAfterStep: %s has a merge conflict in %s. Finish the merge there, or stop it with git merge --abort, and start the run again", path, top)
		case strings.HasSuffix(path, "/"):
			u.repos = append(u.repos, path)
		// What git calls gone is gone, also when the disk has another file for that name: where
		// upper and lower case are one, that is the new name of a file that was renamed.
		case state[1] == 'D', state == "D ":
			if _, again := u.files[path]; !again {
				u.files[path] = ""
			}
		default:
			if u.files[path], err = onDisk(filepath.Join(top, path)); err != nil {
				return u, err
			}
		}
	}
	return u, nil
}

// onDisk is a short text that changes with the content and the mode of a file.
func onDisk(path string) (string, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOTDIR): // a folder became a file
		return "", nil
	case err != nil:
		return "", err
	case info.Mode()&os.ModeSymlink != 0:
		to, err := os.Readlink(path)
		sum := sha256.Sum256([]byte(to))
		return "link " + hex.EncodeToString(sum[:12]), err
	case !info.Mode().IsRegular():
		return info.Mode().String(), nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrPermission) {
		return "cannot be read", nil // git says so too, if it is to be committed
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	kind := "file "
	if info.Mode()&0o100 != 0 {
		kind = "program "
	}
	return kind + hex.EncodeToString(h.Sum(nil)[:12]), nil
}

func gitTrouble(command, out string, err error) error {
	if out = strings.TrimSpace(out); out != "" {
		return fmt.Errorf("commitAfterStep: git %s failed: %w\n%s", command, err, truncate(out, 2000))
	}
	return fmt.Errorf("commitAfterStep: git %s failed: %w", command, err)
}

// CountUncommitted is how many files of a worktree are changed or new, and not committed.
func CountUncommitted(ctx context.Context, top string) (int, error) {
	u, err := readUncommitted(ctx, top, defaultGitRunner)
	return len(u.files) + len(u.repos), err
}

// sharedFolder is what a run knows of a folder that it does not have for itself. It knows when a
// file changed, and never who did it.
type sharedFolder struct {
	Branch string            `json:"branch"` // when the run came
	Last   map[string]string `json:"last"`   // what was changed at the last look, as hashes
	Before map[string]bool   `json:"before"` // changed when the run came
	Work   map[string]bool   `json:"work"`   // changed while a step was at work
	Wait   map[string]bool   `json:"wait"`   // changed while the run waited, or right after
}

func newSharedFolder(branch string, now map[string]string) *sharedFolder {
	s := &sharedFolder{Branch: branch, Last: now, Before: map[string]bool{}, Work: map[string]bool{}, Wait: map[string]bool{}}
	for path := range now {
		s.Before[path] = true
	}
	return s
}

// look takes over what changed since the last look. A file that is committed is forgotten.
func (s *sharedFolder) look(now map[string]string, working bool) {
	for path, state := range now {
		if was, open := s.Last[path]; open && was == state {
			continue
		}
		if working {
			s.Work[path] = true
		} else {
			s.Wait[path] = true
		}
	}
	for _, list := range []map[string]bool{s.Before, s.Work, s.Wait} {
		maps.DeleteFunc(list, func(path string, _ bool) bool { _, open := now[path]; return !open })
	}
	s.Last = now
}

// toCommit are the files that changed while a step was at work, and were as committed when the
// run came. notes name them, and all others.
func (s *sharedFolder) toCommit() (files, notes []string) {
	var both, before, waited, again []string
	for path := range s.Last {
		switch changed := s.Work[path] || s.Wait[path]; {
		case s.Before[path] && changed:
			both = append(both, path)
		case s.Before[path]:
			before = append(before, path)
		case s.Work[path]:
			files = append(files, path)
			if s.Wait[path] {
				again = append(again, path)
			}
		default:
			waited = append(waited, path)
		}
	}
	add := func(list []string, text string) {
		if len(list) > 0 {
			notes = append(notes, fmt.Sprintf(text, plural(len(list), "file", "files"), someFiles(list)))
		}
	}
	add(files, "This folder is shared, so the commit is of what changed in it while a step was at work, whoever changed it. That is %s: %s.")
	add(again, "Of these, %s changed also while the run waited, or right after: %s.")
	add(waited, "Not in the commit of this step: %s that changed while the run waited, or right after: %s.")
	add(both, "Not in the commit of this step: %s that had changes when the run first looked here, and changed again since: %s.")
	add(before, "Not in the commit of this step: %s that had changes when the run first looked here: %s.")
	return files, notes
}

// runFiles commits what the steps of a run changed. In a worktree that is there for this run,
// that is everything. Any other folder is shared: only what changed while a step was at work
// counts, and not what changes while the run waits for a person.
type runFiles struct {
	store  *store.Store
	run    domain.Ref
	runner GitRunner // nil when nothing is to be noted
	saved  string    // a file with shared; only the latest is kept
	shared map[string]*sharedFolder

	top     string // the shared folder that a step is at work in now
	waiting bool
	failed  error // of a look between
}

// newRunFiles takes over what the run has noted already. A run without a step that commits notes
// nothing, and so does one that BRIGHT_NO_EXEC=1 keeps from running git.
func newRunFiles(st *store.Store, run domain.Ref, steps []StepSpec, runner GitRunner) (*runFiles, error) {
	r := &runFiles{store: st, run: run, shared: map[string]*sharedFolder{}}
	if !slices.ContainsFunc(steps, func(s StepSpec) bool { return s.CommitAfterStep }) {
		return r, nil
	}
	if runner == nil {
		if os.Getenv("BRIGHT_NO_EXEC") == "1" {
			return r, nil
		}
		runner = defaultGitRunner
	}
	r.runner, r.saved = runner, filepath.Join(RunArtifactsDir(st, run.ID), "changed-files.json")
	raw, err := os.ReadFile(r.saved)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &r.shared)
	}
	if err != nil {
		return nil, fmt.Errorf("read which files the run changed: %w", err)
	}
	return r, nil
}

// owns reports whether a worktree is there for this run. Its record says so. That a run did
// something in a worktree, which its runId tells, is not enough.
func (r *runFiles) owns(ctx context.Context, top string) (bool, error) {
	if !InspectGitDir(top).IsWorktree {
		return false, nil
	}
	recs, err := r.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"madeForRun": r.run.ID}})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(recs, func(wt domain.Record) bool {
		path := domain.ResolveCwd(wt.StringProp("path"))
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		return path == top && wt.StringProp("status") != "removed"
	}), nil
}

// begin looks at the folder before a step. commits is whether the step needs a repo there.
func (r *runFiles) begin(ctx context.Context, cwd string, commits bool) error {
	r.top, r.waiting, r.failed = "", false, nil
	if r.runner == nil {
		return nil
	}
	top, gitDir, err := r.where(ctx, cwd)
	if err != nil {
		if commits {
			return err
		}
		return nil
	}
	c := stepCommit{runner: r.runner, top: top, gitDir: gitDir}
	if c.isOpen() {
		unlock, err := lockCommits(ctx, gitDir)
		if err != nil {
			return err
		}
		err = c.finishEarlier(ctx)
		unlock()
		if err != nil {
			return err
		}
	}
	if own, err := r.owns(ctx, top); own || err != nil {
		return err
	}
	r.top = top
	_, err = r.look(ctx, top, false)
	return err
}

// waits is told whenever a step begins or stops waiting for a person.
func (r *runFiles) waits(ctx context.Context, waiting bool) {
	if r.top == "" || r.failed != nil || waiting == r.waiting {
		return
	}
	_, r.failed = r.look(ctx, r.top, !r.waiting)
	r.waiting = waiting
}

// look takes over what changed in a shared folder since the last look.
func (r *runFiles) look(ctx context.Context, top string, working bool) (uncommitted, error) {
	now, err := readUncommitted(ctx, top, r.runner)
	if err != nil {
		return now, err
	}
	if s := r.shared[top]; s != nil {
		s.look(now.files, working)
	} else {
		r.shared[top] = newSharedFolder(r.branch(ctx, top), now.files)
	}
	return now, r.save()
}

// branch is empty when no branch is checked out.
func (r *runFiles) branch(ctx context.Context, top string) string {
	out, err := r.runner(ctx, top, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// end looks at the folder after a step, also after one that failed: a later one can commit.
func (r *runFiles) end(ctx context.Context) error {
	if r.top == "" {
		return nil
	}
	err := r.failed
	if err == nil {
		_, err = r.look(ctx, r.top, !r.waiting)
	}
	r.top, r.waiting, r.failed = "", false, nil
	return err
}

func (r *runFiles) save() error {
	raw, err := json.Marshal(r.shared)
	if err != nil {
		return err
	}
	if err := os.WriteFile(r.saved+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(r.saved+".new", r.saved)
}

// where gives the top folder of the worktree, and the folder with what git knows of it alone.
func (r *runFiles) where(ctx context.Context, cwd string) (top, gitDir string, err error) {
	out, err := r.runner(ctx, cwd, "rev-parse", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return "", "", gitTrouble("rev-parse", out, err)
	}
	top, gitDir, ok := strings.Cut(strings.TrimSpace(out), "\n")
	if !ok || strings.Contains(gitDir, "\n") {
		return "", "", fmt.Errorf("commitAfterStep: git does not say where %s belongs: %s", cwd, truncate(out, 200))
	}
	return top, gitDir, nil
}

// commit commits the work of the run in the folder where it is now. began is where the step
// began. notes say what is in the commit, and what is not. The repo's own hooks run, and can
// refuse.
func (r *runFiles) commit(ctx context.Context, began, cwd, msg string) (committed bool, notes []string, err error) {
	if r.runner == nil {
		return false, nil, nil
	}
	top, gitDir, err := r.where(ctx, cwd)
	if err != nil {
		return false, nil, err
	}
	if old, _, err := r.where(ctx, began); err == nil && old != top {
		notes = append(notes, "The run works in "+top+" now, so the commit is made there, and not in "+old+"."+r.leftIn(ctx, old))
	}
	unlock, err := lockCommits(ctx, gitDir)
	if err != nil {
		return false, notes, err
	}
	defer unlock()
	if err := (stepCommit{runner: r.runner, top: top, gitDir: gitDir}).finishEarlier(ctx); err != nil {
		return false, notes, err
	}
	own, err := r.owns(ctx, top)
	if err != nil {
		return false, notes, err
	}
	for try := 1; ; try++ {
		files, states, more, err := r.pick(ctx, top, own)
		if err != nil || len(files) == 0 {
			return false, append(notes, more...), err
		}
		c := stepCommit{runner: r.runner, top: top, gitDir: gitDir, files: files}
		in, hooks, err := c.make(ctx, states, msg)
		if err != nil && try < 5 && ctx.Err() == nil && c.lostOne(states) {
			continue // a file went away after the look
		}
		if err != nil {
			return false, append(notes, more...), err
		}
		if len(in) > 0 {
			notes = append(notes, more...)
		}
		notes = append(notes, hooks...)
		if !own {
			_, err = r.look(context.WithoutCancel(ctx), top, false)
		}
		return len(in) > 0, notes, err
	}
}

// pick are the files that are to be committed, and what is to be said of them and of others.
func (r *runFiles) pick(ctx context.Context, top string, own bool) (files []string, states map[string]string, notes []string, err error) {
	if own {
		now, err := readUncommitted(ctx, top, r.runner)
		if len(now.repos) > 0 {
			notes = append(notes, "Not in the commit of this step: "+someFiles(now.repos)+". That is a git repo of its own.")
		}
		return slices.Collect(maps.Keys(now.files)), now.files, notes, err
	}
	now, err := r.look(ctx, top, false)
	if err != nil {
		return nil, nil, nil, err
	}
	shared := r.shared[top]
	if files, notes = shared.toCommit(); len(files) == 0 {
		return nil, now.files, notes, nil
	}
	if branch := r.branch(ctx, top); branch != shared.Branch {
		name := func(s string) string {
			if s == "" {
				return "no branch"
			}
			return s
		}
		return nil, now.files, []string{fmt.Sprintf("Nothing is committed: %s was on %s when the run came, and is on %s now. Not committed: %s.", top, name(shared.Branch), name(branch), someFiles(files))}, nil
	}
	return files, now.files, notes, nil
}

// leftIn says what is not committed in the folder where the run was before.
func (r *runFiles) leftIn(ctx context.Context, top string) string {
	now, err := readUncommitted(ctx, top, r.runner)
	if err != nil || len(now.files) == 0 {
		return ""
	}
	return fmt.Sprintf(" There %s not committed: %s.", plural(len(now.files), "file is", "files are"), someFiles(slices.Collect(maps.Keys(now.files))))
}

func someFiles(files []string) string {
	const most = 50
	slices.Sort(files)
	names := strings.Join(files[:min(len(files), most)], ", ")
	if len(files) > most {
		names += fmt.Sprintf(" and %d more", len(files)-most)
	}
	return names
}
