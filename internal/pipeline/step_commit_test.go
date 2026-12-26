package pipeline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

func noted(t *testing.T, st *store.Store, run domain.Ref, cwd string) *runFiles {
	t.Helper()
	r, err := newRunFiles(t.Context(), st, run, committing, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.note(t.Context(), cwd, false); err != nil {
		t.Fatal(err)
	}
	return r
}

func inCommit(t *testing.T, repo string) string {
	t.Helper()
	return gitIn(t, repo, "show", "--name-status", "--format=", "HEAD")
}

func TestCommitTakesAllThatTheRunChangedAlsoAfterARestart(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "theirs", "their work\n")
	write(t, repo, "their new", "x\n")
	write(t, repo, "both", "their part\n")
	gitIn(t, repo, "add", "theirs")

	st, run := newRun(t)
	noted(t, st, run, repo)
	write(t, repo, "mine", "two\n")
	write(t, repo, "made*", "new\n")
	write(t, repo, "both", "their part\nand mine\n")
	if err := os.Remove(filepath.Join(repo, "old")); err != nil {
		t.Fatal(err)
	}

	// The daemon restarts here: all that is known comes from the run record.
	r := noted(t, st, run, repo)
	committed, left, err := r.commit(t.Context(), repo, "checkpoint")
	if err != nil || !committed || !slices.Equal(left, []string{"both"}) {
		t.Fatalf("committed %v, left %v, %v", committed, left, err)
	}
	if got := inCommit(t, repo); got != "A\tmade*\nM\tmine\nD\told" {
		t.Errorf("the commit holds\n%s", got)
	}
	if got := gitIn(t, repo, "diff", "--cached", "--name-only"); got != "theirs" {
		t.Errorf("staged is now %q", got)
	}
	rec, err := st.Get(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if text := domain.FormatValue(rec.Props[filesBefore]); strings.Contains(text, "their work") || len(r.noted) != 1 || len(r.noted[0].Files) != 3 {
		t.Errorf("the run says %s", text)
	}
}

func TestCommitObeysTheHookOfTheRepo(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := noted(t, st, run, repo)
	write(t, repo, "made", "new\n")
	write(t, filepath.Join(repo, ".git", "hooks"), "pre-commit", "#!/bin/sh\necho no tests >&2\nexit 1\n")
	if committed, _, err := r.commit(t.Context(), repo, "checkpoint"); committed || err == nil || !strings.Contains(err.Error(), "no tests") {
		t.Errorf("committed %v, %v", committed, err)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "?? made" {
		t.Errorf("after the refusal: %q", got)
	}
}

// A step can make a worktree and work in it before the run knows of it.
func TestCommitTakesAllInAWorktreeThatTheRunMade(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := noted(t, st, run, repo)
	wt := repo + "-made"
	gitIn(t, repo, "worktree", "add", "-q", "-b", "made", wt)
	write(t, wt, "mine", "two\n")
	if err := r.note(t.Context(), wt, true); err != nil {
		t.Fatal(err)
	}
	if committed, _, err := r.commit(t.Context(), wt, "checkpoint"); err != nil || !committed {
		t.Fatalf("committed %v, %v", committed, err)
	}
	if got := inCommit(t, wt); got != "M\tmine" {
		t.Errorf("the commit holds\n%s", got)
	}
}

// Two runs in one worktree: the later one leaves the files of the first alone. The first one
// cannot tell what the later one makes from its own work, and commits that too.
func TestTwoRunsInOneWorktree(t *testing.T) {
	repo := newRepo(t)
	st, one := newRun(t)
	first := noted(t, st, one, repo)
	write(t, repo, "mine", "first\n")
	second := noted(t, st, addRun(t, st), repo)
	write(t, repo, "old", "second\n")
	if _, _, err := second.commit(t.Context(), repo, "second"); err != nil {
		t.Fatal(err)
	}
	if got := inCommit(t, repo); got != "M\told" {
		t.Errorf("the later run committed\n%s", got)
	}
	write(t, repo, "both", "second\n")
	if _, _, err := first.commit(t.Context(), repo, "first"); err != nil {
		t.Fatal(err)
	}
	if got := inCommit(t, repo); got != "M\tboth\nM\tmine" {
		t.Errorf("the first run committed\n%s", got)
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
