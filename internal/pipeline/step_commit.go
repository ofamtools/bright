package pipeline

import (
	"cmp"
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

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// uncommitted are the files of a worktree that are changed and not committed, at one moment.
type uncommitted struct {
	files map[string]string // by path from the top: what is on disk, or "" for a file that is gone
	repos []string          // git repos inside this one, which no commit takes
	open  []string          // files with a merge conflict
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
			u.open = append(u.open, path)
			if u.files[path], err = onDisk(filepath.Join(top, path)); err != nil {
				return u, err
			}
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

// noConflict refuses a commit while there is a conflict. A step that does not commit goes on.
func noConflict(u uncommitted, top string) error {
	if len(u.open) == 0 {
		return nil
	}
	return fmt.Errorf("commitAfterStep: %s has a merge conflict in %s. Finish the merge there, or stop it with git merge --abort, and start the run again", someFiles(u.open), top)
}

// notTaken names what is in repos inside this one: a commit here cannot take that.
func notTaken(ctx context.Context, u uncommitted, top string, runner GitRunner) (notes []string, err error) {
	if len(u.repos) > 0 {
		notes = append(notes, "Not in the commit of this step: "+someFiles(u.repos)+". That is a git repo of its own.")
	}
	if _, err := os.Lstat(filepath.Join(top, ".gitmodules")); err != nil {
		return notes, nil
	}
	out, err := runner(ctx, top, "status", "--porcelain=v2", "--branch", "-z", "--no-renames", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return notes, gitTrouble("status", out, err)
	}
	var inside []string
	for entry := range strings.SplitSeq(out, "\x00") {
		// 1 XY sub mH mI mW hH hI path, where sub is S and then C, M and U for what changed in it
		f := strings.SplitN(entry, " ", 9)
		if len(f) == 9 && f[0] == "1" && f[2][0] == 'S' && strings.ContainsAny(f[2][1:], "MU") {
			inside = append(inside, f[8])
		}
	}
	if len(inside) > 0 {
		notes = append(notes, "Not in the commit of this step: what is not committed inside the submodule "+someFiles(inside)+".")
	}
	return notes, nil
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

// CountUncommitted is how many files of a worktree are changed or new, and not committed. Without
// git that is not known, which is not the same as none.
func CountUncommitted(ctx context.Context, top string) (int, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return 0, errors.New("BRIGHT_NO_EXEC=1 keeps Bright from running git")
	}
	u, err := readUncommitted(ctx, top, defaultGitRunner)
	return len(u.files) + len(u.repos), err
}

// sharedFolder is what a run knows of a folder that it does not have for itself. It knows when a
// file changed, and never who did it.
type sharedFolder struct {
	Last   map[string]string `json:"last"`   // what was changed at the last look, as hashes
	Before map[string]bool   `json:"before"` // changed when the run came
	Work   map[string]bool   `json:"work"`   // changed while a step was at work
	Wait   map[string]bool   `json:"wait"`   // changed while the run waited, or right after
}

func newSharedFolder(now map[string]string) *sharedFolder {
	s := &sharedFolder{Last: now, Before: map[string]bool{}, Work: map[string]bool{}, Wait: map[string]bool{}}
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
// run came. again are those of them that changed also while it waited. notes name all others.
func (s *sharedFolder) toCommit() (files, again, notes []string) {
	var both, before, waited []string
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
	notes = addNames(notes, waited, "Not in the commit of this step: %s that changed while the run waited, or right after: %s.")
	notes = addNames(notes, both, "Not in the commit of this step: %s that had changes when the run first looked here, and changed again since: %s.")
	notes = addNames(notes, before, "Not in the commit of this step: %s that had changes when the run first looked here: %s.")
	return files, again, notes
}

// addNames adds a note with the number of files and their names, if there are any.
func addNames(notes, files []string, text string) []string {
	if len(files) == 0 {
		return notes
	}
	return append(notes, fmt.Sprintf(text, plural(len(files), "file", "files"), someFiles(files)))
}

// knownFolders is what a run keeps of the folders it works in, by their top.
type knownFolders struct {
	Shared   map[string]*sharedFolder `json:"shared"`
	Branches map[string]string        `json:"branches"` // when the run came, "" for none
}

const changedFiles = "changed-files.json"

// runFiles commits what the steps of a run changed. In a worktree that is there for this run,
// that is everything. Any other folder is shared: only what changed while a step was at work
// counts, and not what changes while the run waits for a person.
type runFiles struct {
	store  *store.Store
	run    domain.Ref
	step   string    // the ID of the step that commits
	runner GitRunner // nil when nothing is to be noted
	saved  string    // a file with known; only the latest is kept
	known  knownFolders

	earlier []string // notes of a commit that was finished, for the next one

	top     string // the shared folder that a step is at work in now
	waiting bool
	failed  error // of a look between
}

// newRunFiles takes over what the run has noted already. A run without a step that commits notes
// nothing, and so does one that BRIGHT_NO_EXEC=1 keeps from running git.
func newRunFiles(st *store.Store, run domain.Ref, steps []StepSpec, runner GitRunner) (*runFiles, error) {
	r := &runFiles{store: st, run: run, known: knownFolders{Shared: map[string]*sharedFolder{}, Branches: map[string]string{}}}
	if !slices.ContainsFunc(steps, func(s StepSpec) bool { return s.CommitAfterStep }) {
		return r, nil
	}
	if runner == nil {
		if os.Getenv("BRIGHT_NO_EXEC") == "1" {
			return r, nil
		}
		runner = defaultGitRunner
	}
	r.runner, r.saved = runner, filepath.Join(RunArtifactsDir(st, run.ID), changedFiles)
	raw, err := os.ReadFile(r.saved)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &r.known)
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
		notes, err := c.finishEarlier(ctx)
		unlock()
		if err != nil {
			return err
		}
		r.earlier = append(r.earlier, notes...)
	}
	if err := r.arrive(ctx, top); err != nil {
		return err
	}
	if own, err := r.owns(ctx, top); own || err != nil {
		return err
	}
	r.top = top
	now, err := r.look(ctx, top, false)
	if err == nil && commits {
		err = noConflict(now, top)
	}
	return err
}

// arrive notes the branch of a folder that the run was not in before.
func (r *runFiles) arrive(ctx context.Context, top string) error {
	if _, been := r.known.Branches[top]; been {
		return nil
	}
	r.known.Branches[top] = r.branch(ctx, top)
	return r.save()
}

// commitsFor says which step the next commit is of.
func (r *runFiles) commitsFor(step string) { r.step = step }

// goesOn takes over what changed in a shared folder while Bright was not there. The step that goes on
// was at work all the time, or waited.
func (r *runFiles) goesOn(ctx context.Context, cwd string, working bool) error {
	if r.runner == nil {
		return nil
	}
	top, _, err := r.where(ctx, cwd)
	if err != nil || r.known.Shared[top] == nil {
		return nil
	}
	_, err = r.look(ctx, top, working)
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
	if s := r.known.Shared[top]; s != nil {
		s.look(now.files, working)
	} else {
		r.known.Shared[top] = newSharedFolder(now.files)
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
	raw, err := json.Marshal(r.known)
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
	earlier, err := (stepCommit{runner: r.runner, top: top, gitDir: gitDir}).finishEarlier(ctx)
	for _, note := range append(r.earlier, earlier...) {
		notes = append(notes, "Bright was stopped during an earlier commit. "+note)
	}
	r.earlier = nil
	if err != nil {
		return false, notes, err
	}
	if err := r.arrive(ctx, top); err != nil {
		return false, notes, err
	}
	own, err := r.owns(ctx, top)
	if err != nil {
		return false, notes, err
	}
	for try := 1; ; try++ {
		p, err := r.pick(ctx, top, own)
		if err != nil || len(p.files) == 0 {
			return false, append(notes, p.notes...), err
		}
		c := stepCommit{runner: r.runner, top: top, gitDir: gitDir, files: p.files}
		done, err := r.remember(c)
		if err != nil {
			return false, notes, err
		}
		in, more, err := c.make(ctx, p.states, msg)
		done()
		if err != nil && try < 5 && ctx.Err() == nil && c.lostOne(p.states) {
			continue // a file went away after the look
		}
		if err != nil {
			return false, append(notes, p.notes...), err
		}
		notes = append(notes, said(p, in, own)...)
		notes = append(notes, more...)
		if !own {
			_, err = r.look(context.WithoutCancel(ctx), top, false)
		}
		return len(in) > 0, notes, err
	}
}

// picked are the files for a commit.
type picked struct {
	files, again []string          // again: those that changed also while the run waited
	states       map[string]string // of all that is not committed
	notes        []string          // on what is not picked
}

// said names the files that the commit took of those that were picked, and then the others.
func said(p picked, in []string, own bool) (notes []string) {
	taken := func(files []string) []string {
		return slices.DeleteFunc(slices.Clone(files), func(path string) bool { return !slices.Contains(in, path) })
	}
	text := "This folder is shared, so the commit is of what changed in it while a step was at work, whoever changed it. That is %s: %s."
	if own {
		text = "This worktree is there for this run, so the commit is of all that was not committed in it, whoever changed it. That is %s: %s."
	}
	notes = addNames(notes, taken(p.files), text)
	notes = addNames(notes, taken(p.again), "Of these, %s changed also while the run waited, or right after: %s.")
	return append(notes, p.notes...)
}

// pick decides what is to be committed.
func (r *runFiles) pick(ctx context.Context, top string, own bool) (p picked, err error) {
	var now uncommitted
	if own {
		now, err = readUncommitted(ctx, top, r.runner)
		p.files = slices.Collect(maps.Keys(now.files))
	} else if now, err = r.look(ctx, top, false); err == nil {
		p.files, p.again, p.notes = r.known.Shared[top].toCommit()
	}
	if err != nil {
		return picked{}, err
	}
	p.states = now.files
	inside, err := notTaken(ctx, now, top, r.runner)
	p.notes = append(p.notes, inside...)
	if err != nil || len(p.files) == 0 {
		return p, err
	}
	if err := noConflict(now, top); err != nil {
		return p, err
	}
	if came, is := r.known.Branches[top], r.branch(ctx, top); came != is {
		name := func(s string) string { return cmp.Or(s, "no branch") }
		if own {
			p.notes = append(p.notes, fmt.Sprintf("The branch changed during the run: %s was on %s when the run came, and the commit is on %s.", top, name(came), name(is)))
			return p, nil
		}
		p.notes = append([]string{fmt.Sprintf("Nothing is committed: %s was on %s when the run came, and is on %s now. Not committed: %s.", top, name(came), name(is), someFiles(p.files))}, p.notes...)
		p.files = nil
	}
	return p, nil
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
