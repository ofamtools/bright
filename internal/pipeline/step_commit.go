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

// sharedFolder is what a run knows of a folder that it does not have for itself.
type sharedFolder struct {
	Mine  map[string]string `json:"mine"`  // changed while a step was at work: what it left, as a hash
	Mixed map[string]bool   `json:"mixed"` // changed by a step and by others too
}

func newSharedFolder() *sharedFolder {
	return &sharedFolder{Mine: map[string]string{}, Mixed: map[string]bool{}}
}

// learn takes over what changed between two looks, while a step was at work.
func (s *sharedFolder) learn(before, after map[string]string) {
	for path := range s.Mixed {
		if _, still := after[path]; !still {
			delete(s.Mixed, path)
		}
	}
	for path, left := range s.Mine {
		if was, open := before[path]; !open {
			delete(s.Mine, path) // somebody committed it, or took it back
		} else if was != left {
			delete(s.Mine, path)
			s.Mixed[path] = true
		}
	}
	for path, now := range after {
		was, open := before[path]
		_, mine := s.Mine[path]
		switch {
		case open && was == now, s.Mixed[path]:
		case open && !mine:
			s.Mixed[path] = true
		default:
			s.Mine[path] = now
		}
	}
	maps.DeleteFunc(s.Mine, func(path, _ string) bool { _, still := after[path]; return !still })
}

// toCommit are the files that are still as a step left them, and those that are not.
// The others were changed before the run came, or while it waited.
func (s *sharedFolder) toCommit(now map[string]string) (files, left, others []string) {
	for path, state := range now {
		if was, mine := s.Mine[path]; mine && was == state {
			files = append(files, path)
		} else if mine || s.Mixed[path] {
			left = append(left, path)
		} else {
			others = append(others, path)
		}
	}
	return files, left, others
}

// committed forgets files, but not one that a hook changed after it was committed.
func (s *sharedFolder) committed(files []string, now map[string]string) {
	for _, path := range files {
		delete(s.Mine, path)
		if state, still := now[path]; still {
			s.Mine[path] = state
		}
	}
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

	top    string            // the shared folder that a step is at work in now
	before map[string]string // what was changed there when it began, or went on
	failed error             // of a look between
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
	r.top, r.before, r.failed = "", nil, nil
	if r.runner == nil {
		return nil
	}
	top, _, err := r.where(ctx, cwd)
	if err != nil {
		if commits {
			return err
		}
		return nil
	}
	if own, err := r.owns(ctx, top); own || err != nil {
		return err
	}
	now, err := readUncommitted(ctx, top, r.runner)
	if err != nil {
		return err
	}
	r.top, r.before = top, now.files
	return nil
}

// waits is told whenever a step begins or stops waiting for a person. What changes meanwhile is
// not from the step.
func (r *runFiles) waits(ctx context.Context, waiting bool) {
	if r.top == "" || r.failed != nil || waiting == (r.before == nil) {
		return
	}
	if waiting {
		r.failed = r.look(ctx)
		return
	}
	now, err := readUncommitted(ctx, r.top, r.runner)
	r.before, r.failed = now.files, err
}

// look takes over what changed since the last look.
func (r *runFiles) look(ctx context.Context) error {
	now, err := readUncommitted(ctx, r.top, r.runner)
	if err != nil {
		return err
	}
	if r.shared[r.top] == nil {
		r.shared[r.top] = newSharedFolder()
	}
	r.shared[r.top].learn(r.before, now.files)
	r.before = nil
	return r.save()
}

// end looks at the folder after a step, also after one that failed: a later one can commit.
func (r *runFiles) end(ctx context.Context) error {
	if r.top == "" {
		return nil
	}
	err := r.failed
	if err == nil && r.before != nil {
		err = r.look(ctx)
	}
	r.top, r.before, r.failed = "", nil, nil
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

// commit commits the work of the run in the folder. notes say what is not in the commit, what is
// in it besides, and what can be in it. The repo's own hooks run, and can refuse.
func (r *runFiles) commit(ctx context.Context, cwd, msg string) (committed bool, notes []string, err error) {
	if r.runner == nil {
		return false, nil, nil
	}
	top, gitDir, err := r.where(ctx, cwd)
	if err != nil {
		return false, nil, err
	}
	own, err := r.owns(ctx, top)
	if err != nil {
		return false, nil, err
	}
	unlock, err := lockCommits(ctx, gitDir)
	if err != nil {
		return false, nil, err
	}
	defer unlock()
	now, err := readUncommitted(ctx, top, r.runner)
	if err != nil {
		return false, nil, err
	}
	var files, left, others []string
	shared := r.shared[top]
	switch {
	case own:
		files = slices.Collect(maps.Keys(now.files))
	case shared != nil:
		files, left, others = shared.toCommit(now.files)
	}
	if len(left) > 0 {
		notes = append(notes, "Not in the commit of this step: "+someFiles(left)+". Changed by others too, before the step or while the run waited. It is still on disk, not committed.")
	}
	if len(others) > 0 {
		notes = append(notes, "Not in the commit of this step, because no step of this run changed it: "+someFiles(others)+".")
	}
	if own && len(now.repos) > 0 {
		notes = append(notes, "Not in the commit of this step: "+someFiles(now.repos)+". That is a git repo of its own.")
	}
	if len(files) == 0 {
		return false, notes, nil
	}
	c := stepCommit{runner: r.runner, top: top, gitDir: gitDir, files: files}
	in, more, err := c.make(ctx, now.files, msg)
	if err != nil {
		return false, notes, err
	}
	notes = append(notes, more...)
	if !own && shared != nil {
		if len(in) > 0 {
			notes = append(notes, "Others can work in this folder too. What they changed while a step was at work is in the commit as well. A worktree of its own keeps a run apart.")
		}
		after, err := readUncommitted(context.WithoutCancel(ctx), top, r.runner)
		if err == nil {
			shared.committed(files, after.files)
			err = r.save()
		}
		if err != nil {
			return len(in) > 0, notes, err
		}
	}
	return len(in) > 0, notes, nil
}

func someFiles(files []string) string {
	const most = 10
	slices.Sort(files)
	names := strings.Join(files[:min(len(files), most)], ", ")
	if len(files) > most {
		names += fmt.Sprintf(" and %d more", len(files)-most)
	}
	return names
}
