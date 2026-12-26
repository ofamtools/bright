package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

var committing = []StepSpec{{ID: "write"}, {ID: "check", CommitAfterStep: true}}

func newRun(t *testing.T) (*store.Store, domain.Ref) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, addRun(t, st)
}

func addRun(t *testing.T, st *store.Store) domain.Ref {
	t.Helper()
	rec, err := st.Create(t.Context(), "run", "", map[string]any{"title": "r"})
	if err != nil {
		t.Fatal(err)
	}
	return rec.Ref()
}

func filesOf(t *testing.T, st *store.Store, run domain.Ref) *runFiles {
	t.Helper()
	r, err := newRunFiles(st, run, committing, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(r.saved)) })
	return r
}

// step does work as a step of the run does it.
func step(t *testing.T, r *runFiles, cwd string, work func()) {
	t.Helper()
	if err := r.begin(t.Context(), cwd, true); err != nil {
		t.Fatal(err)
	}
	work()
	if err := r.end(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func mustCommit(t *testing.T, r *runFiles, cwd string) string {
	t.Helper()
	committed, notes, err := r.commit(t.Context(), cwd, "checkpoint")
	if err != nil || !committed {
		t.Fatalf("committed %v, %v, %v", committed, notes, err)
	}
	return strings.Join(notes, "\n")
}

func hook(t *testing.T, repo, script string) {
	t.Helper()
	write(t, filepath.Join(repo, ".git", "hooks"), "pre-commit", "#!/bin/sh\n"+script+"\n")
}

func inCommit(t *testing.T, repo string) string {
	t.Helper()
	return gitIn(t, repo, "show", "--name-status", "--format=", "HEAD")
}

func TestInASharedFolderOnlyWorkOfStepsIsCommitted(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "theirs", "their work\n")
	write(t, repo, "both", "their part\n")
	gitIn(t, repo, "add", "theirs")

	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {
		write(t, repo, "mine", "two\n")
		write(t, repo, "made*", "new\n")
		write(t, repo, "both", "their part\nand mine\n")
		if err := os.Remove(filepath.Join(repo, "old")); err != nil {
			t.Fatal(err)
		}
		// The agent asks something, and somebody else goes on meanwhile.
		r.waits(t.Context(), true)
		write(t, repo, "while waiting", "x\n")
		r.waits(t.Context(), false)
		write(t, repo, "after the answer", "x\n")
	})
	write(t, repo, "between steps", "x\n")

	// What the run knows is still there for another program.
	r = filesOf(t, st, run)
	step(t, r, repo, func() {})
	notes := mustCommit(t, r, repo)
	if got := inCommit(t, repo); got != "A\tafter the answer\nA\tmade*\nM\tmine\nD\told" {
		t.Errorf("the commit holds\n%s", got)
	}
	for _, want := range []string{"Not in the commit of this step: both.", "changed it: between steps, theirs, while waiting.", "Others can work in this folder too"} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes do not say %q:\n%s", want, notes)
		}
	}
	if got := gitIn(t, repo, "diff", "--cached", "--name-only"); got != "theirs" {
		t.Errorf("staged is now %q", got)
	}
	if text, _ := os.ReadFile(r.saved); len(text) == 0 || strings.Contains(string(text), "their part") {
		t.Errorf("the run has saved %q", text)
	}
	rec, err := st.Get(t.Context(), run)
	if err != nil || strings.Contains(domain.FormatValue(rec.Props), "mine") {
		t.Errorf("the record of the run grew: %v, %v", rec.Props, err)
	}
}

func TestAWorktreeForTheRunIsCommittedWhole(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	wt := repo + "-made"
	gitIn(t, repo, "worktree", "add", "-q", "-b", "made", wt)
	rec, err := st.Create(t.Context(), "worktree", "wt-1", map[string]any{"path": wt, "runId": run.ID, "status": "active"})
	if err != nil {
		t.Fatal(err)
	}
	write(t, wt, "early", "before the first step\n")
	r := filesOf(t, st, run)
	step(t, r, wt, func() {})
	// That the run did something there is not enough.
	if committed, _, err := r.commit(t.Context(), wt, "checkpoint"); committed || err != nil {
		t.Fatalf("committed %v, %v", committed, err)
	}
	if _, err := st.Patch(t.Context(), rec.Ref(), map[string]any{"madeForRun": run.ID}); err != nil {
		t.Fatal(err)
	}
	step(t, r, wt, func() { write(t, wt, "mine", "two\n") })
	if notes := mustCommit(t, r, wt); notes != "" {
		t.Errorf("notes: %s", notes)
	}
	if got := inCommit(t, wt); got != "A\tearly\nM\tmine" {
		t.Errorf("the commit holds\n%s", got)
	}
}

func TestCommitObeysTheHookOfTheRepo(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() { write(t, repo, "made", "new\n") })
	hook(t, repo, "echo no tests >&2; exit 1")
	if committed, _, err := r.commit(t.Context(), repo, "checkpoint"); committed || err == nil || !strings.Contains(err.Error(), "no tests") {
		t.Errorf("committed %v, %v", committed, err)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "?? made" {
		t.Errorf("after the refusal: %q", got)
	}
}

func TestTwoRunsCommitAtOnce(t *testing.T) {
	repo := newRepo(t)
	hook(t, repo, "sleep 0.05")
	st, one := newRun(t)
	runs := []*runFiles{filesOf(t, st, one), filesOf(t, st, addRun(t, st))}
	for round := range 6 {
		for i, r := range runs {
			step(t, r, repo, func() { write(t, repo, fmt.Sprintf("new-%d-%d", round, i), "x\n") })
		}
		var all sync.WaitGroup
		for _, r := range runs {
			all.Go(func() {
				if _, _, err := r.commit(t.Context(), repo, "checkpoint"); err != nil {
					t.Error(err)
				}
			})
		}
		all.Wait()
		if got := gitIn(t, repo, "status", "--porcelain"); got != "" {
			t.Fatalf("round %d leaves\n%s", round, got)
		}
	}
}

func TestAHookThatFormatsLeavesNothingStaged(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	hook(t, repo, "echo formatted > mine; git add mine")
	step(t, r, repo, func() {
		write(t, repo, "mine", "raw\n")
		gitIn(t, repo, "add", "mine")
	})
	mustCommit(t, r, repo)
	if got := gitIn(t, repo, "status", "--porcelain"); got != "" {
		t.Errorf("after the commit: %q", got)
	}
	// Now the hook makes of the change what is committed already.
	step(t, r, repo, func() { write(t, repo, "mine", "raw again\n") })
	if committed, _, err := r.commit(t.Context(), repo, "checkpoint"); committed || err != nil {
		t.Errorf("with nothing to commit: %v, %v", committed, err)
	}
}

func TestAChangeThatWasTakenBackIsNoError(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {
		write(t, repo, "mine", "two\n")
		gitIn(t, repo, "add", "mine")
		write(t, repo, "mine", "one\n") // as it is committed
	})
	if committed, _, err := r.commit(t.Context(), repo, "checkpoint"); committed || err != nil {
		t.Errorf("committed %v, %v", committed, err)
	}
	if got := gitIn(t, repo, "rev-list", "--count", "HEAD"); got != "1" {
		t.Errorf("there are %s commits", got)
	}
}

func TestWhatAHookAddsIsNamed(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "theirs", "their work\n")
	st, run := newRun(t)
	r := filesOf(t, st, run)
	hook(t, repo, "git add -u")
	step(t, r, repo, func() { write(t, repo, "mine", "two\n") })
	if notes := mustCommit(t, r, repo); !strings.Contains(notes, "put more into the commit of this step: theirs.") {
		t.Errorf("the notes say\n%s", notes)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "" {
		t.Errorf("after the commit: %q", got)
	}
}

func TestAHookThatHangsLeavesNoLock(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	hook(t, repo, "touch .git/hangs; sleep 60")
	step(t, r, repo, func() { write(t, repo, "made", "new\n") })
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for range 200 {
			if _, err := os.Stat(filepath.Join(repo, ".git", "hangs")); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()
	start := time.Now()
	if committed, _, err := r.commit(ctx, repo, "checkpoint"); committed || err == nil {
		t.Errorf("committed %v, %v", committed, err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("it took %s to stop", took)
	}
	if locks, _ := filepath.Glob(filepath.Join(repo, ".git", "*.lock")); len(locks) != 1 { // that of Bright
		t.Errorf("left are %v", locks)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "?? made" {
		t.Errorf("after that: %q", got)
	}
	hook(t, repo, "exit 0")
	mustCommit(t, r, repo)
}

func TestRenamesAndFoldersAreCommitted(t *testing.T) {
	repo := newRepo(t)
	if err := os.Mkdir(filepath.Join(repo, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, repo, "folder/a", "one\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-qm", "folder")
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {
		gitIn(t, repo, "mv", "old", "OLD")
		if err := errors.Join(os.RemoveAll(filepath.Join(repo, "folder")), os.Remove(filepath.Join(repo, "mine")), os.Mkdir(filepath.Join(repo, "mine"), 0o755)); err != nil {
			t.Fatal(err)
		}
		write(t, repo, "folder", "now a file\n")
		write(t, repo, "mine/inside", "new\n")
	})
	mustCommit(t, r, repo)
	if got := gitIn(t, repo, "ls-files"); got != "OLD\nboth\nfolder\nmine/inside\ntheirs" {
		t.Errorf("git has\n%s", got)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "" {
		t.Errorf("after the commit: %q", got)
	}
}

func TestAnOpenMergeSaysWhatToDo(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "checkout", "-qb", "side")
	write(t, repo, "old", "side\n")
	gitIn(t, repo, "commit", "-qam", "side")
	gitIn(t, repo, "checkout", "-q", "main")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "main")
	gitIn(t, repo, "merge", "-q", "--no-commit", "side")
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() { write(t, repo, "mine", "two\n") })
	if _, _, err := r.commit(t.Context(), repo, "checkpoint"); err == nil || !strings.Contains(err.Error(), "git merge --abort") {
		t.Errorf("got %v", err)
	}
}

// One step writes and fails once, a later one commits, and the run says what it left out.
func TestRunCommitsTheWorkOfEarlierSteps(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "both", "their part\n")
	st, _ := newRun(t)
	steps := []map[string]any{
		{"id": "s1", "name": "Write", "kind": "shell", "command": "echo more >> both; test -e first || { touch first; exit 1; }; touch second", "loopBackTo": "s1"},
		{"id": "s2", "name": "Check", "kind": "shell", "command": "touch third", "commitAfterStep": true},
	}
	if _, err := st.Create(t.Context(), "pipeline", "pipe-1", map[string]any{"title": "p", "cwd": repo, "useWorktree": false, "steps": steps}); err != nil {
		t.Fatal(err)
	}
	run, err := NewEngine(st, nil, nil).Run(t.Context(), "pipe-1")
	if err != nil || run.StringProp("status") != "passed" {
		t.Fatalf("%v, %v", run.Props, err)
	}
	if got := inCommit(t, repo); got != "A\tfirst\nA\tsecond\nA\tthird" {
		t.Errorf("the commit holds\n%s", got)
	}
	if out := ParseStepLogs(run)[1].Output; !strings.Contains(out, "Not in the commit of this step: both") {
		t.Errorf("the output says %q", out)
	}
}

func TestWhatChangesWhileYouCheckIsNotTheRuns(t *testing.T) {
	repo := newRepo(t)
	st, _ := newRun(t)
	steps := []map[string]any{
		{"id": "s1", "name": "Look", "kind": "gate"},
		{"id": "s2", "name": "Work", "kind": "shell", "command": "touch made", "commitAfterStep": true},
	}
	if _, err := st.Create(t.Context(), "pipeline", "pipe-1", map[string]any{"title": "p", "cwd": repo, "useWorktree": false, "steps": steps}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(st, nil, nil)
	go func() {
		for range 500 {
			time.Sleep(10 * time.Millisecond)
			runs, _ := st.List(context.Background(), domain.Query{Kind: "run"})
			for _, run := range runs {
				if run.StringProp("status") == "needs_input" {
					_ = os.WriteFile(filepath.Join(repo, "yours"), []byte("x\n"), 0o644)
					e.Advance(run.ID, "")
					return
				}
			}
		}
	}()
	run, err := e.Run(t.Context(), "pipe-1")
	if err != nil || run.StringProp("status") != "passed" {
		t.Fatalf("%v, %v", run.Props, err)
	}
	if got := inCommit(t, repo); got != "A\tmade" {
		t.Errorf("the commit holds\n%s", got)
	}
}
