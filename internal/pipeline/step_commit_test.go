package pipeline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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
	committed, notes, err := r.commit(t.Context(), cwd, cwd, "checkpoint")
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
	for _, want := range []string{
		"whoever changed it. That is 4 files: after the answer, made*, mine, old.",
		"2 files that changed while the run waited, or right after: between steps, while waiting.",
		"1 file that had changes when the run first looked here, and changed again since: both.",
		"1 file that had changes when the run first looked here: theirs.",
	} {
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

func TestAFileOfTheStepStaysInWhenItChangesWhileTheRunWaits(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	hook(t, repo, "test -e .git/formatted && exit 0; touch .git/formatted; echo formatted >> mine; exit 1")
	step(t, r, repo, func() {
		write(t, repo, "mine", "two\n")
		r.waits(t.Context(), true)
		write(t, repo, "mine", "two\nand more\n") // right after the answer, before Mabuchii looks
		write(t, repo, "right after", "x\n")
		r.waits(t.Context(), false)
	})
	// The hook changes the file and then fails.
	if committed, _, err := r.commit(t.Context(), repo, repo, "checkpoint"); committed || err == nil {
		t.Fatalf("committed %v, %v", committed, err)
	}
	step(t, r, repo, func() {})
	notes := mustCommit(t, r, repo)
	if got := gitIn(t, repo, "show", "HEAD:mine"); got != "two\nand more\nformatted" {
		t.Errorf("committed is %q", got)
	}
	for _, want := range []string{"Of these, 1 file changed also while the run waited, or right after: mine.", "1 file that changed while the run waited, or right after: right after."} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes do not say %q:\n%s", want, notes)
		}
	}
}

func TestOnAnotherBranchNothingIsCommitted(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {
		write(t, repo, "mine", "two\n")
		gitIn(t, repo, "checkout", "-q", "-b", "elsewhere")
	})
	committed, notes, err := r.commit(t.Context(), repo, repo, "checkpoint")
	if text := strings.Join(notes, " "); committed || err != nil || !strings.Contains(text, "was on main when the run came, and is on elsewhere now. Not committed: mine.") {
		t.Errorf("committed %v, %q, %v", committed, notes, err)
	}
	gitIn(t, repo, "checkout", "-q", "main")
	step(t, r, repo, func() {})
	mustCommit(t, r, repo)
}

func TestAFileThatGoesAwayBeforeTheCommitIsLeftOut(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	lost := false
	r, err := newRunFiles(st, run, committing, func(ctx context.Context, cwd string, args ...string) (string, error) {
		if args[0] == "add" && !lost {
			lost = true
			if err := os.Remove(filepath.Join(repo, "temporary")); err != nil {
				t.Error(err)
			}
		}
		return defaultGitRunner(ctx, cwd, args...)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(r.saved)) })
	step(t, r, repo, func() { write(t, repo, "made", "x\n"); write(t, repo, "temporary", "x\n") })
	if notes := mustCommit(t, r, repo); !lost || strings.Contains(notes, "temporary") {
		t.Errorf("lost %v, and the notes say\n%s", lost, notes)
	}
	if got := inCommit(t, repo); got != "A\tmade" {
		t.Errorf("the commit holds\n%s", got)
	}
}

// TestCommitChild is a program of its own, for the test that kills it.
func TestCommitChild(t *testing.T) {
	repo := os.Getenv("COMMIT_CHILD")
	if repo == "" {
		t.Skip("only for TestMabuchiiStopsDuringAHook")
	}
	st, err := store.Open(os.Getenv("COMMIT_CHILD_DB"))
	if err != nil {
		t.Fatal(err)
	}
	run := addRun(t, st)
	logs := []StepResult{{ID: "write", Name: "Write"}, {ID: "check", Name: "Check", Status: "running", Output: "looked"}}
	if _, err := st.Patch(t.Context(), run, map[string]any{"stepLogs": logs}); err != nil {
		t.Fatal(err)
	}
	r := filesOf(t, st, run)
	r.commitsFor("check")
	step(t, r, repo, func() {
		write(t, repo, "mine", "two\n")
		gitIn(t, repo, "add", "mine")
	})
	_, _, err = r.commit(t.Context(), repo, repo, "checkpoint")
	t.Fatalf("it was to be killed: %v", err)
}

// killedDuringAHook leaves a repo where git goes on with a commit that nobody waits for.
func killedDuringAHook(t *testing.T, db string) (repo string) {
	t.Helper()
	repo = newRepo(t)
	write(t, repo, "theirs", "staged by the owner\n")
	gitIn(t, repo, "add", "theirs")
	hook(t, repo, "touch .git/slow; sleep 1; echo formatted >> mine; git add mine")
	child := exec.Command(os.Args[0], "-test.run=^TestCommitChild$")
	child.Env = append(os.Environ(), "COMMIT_CHILD="+repo, "COMMIT_CHILD_DB="+db)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	for range 500 {
		if _, err := os.Stat(filepath.Join(repo, ".git", "slow")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = child.Process.Kill()
	_ = child.Wait()
	return repo
}

// finished checks that the commit is there, and that only the owner's work is staged.
func finished(t *testing.T, repo string) {
	t.Helper()
	if got := gitIn(t, repo, "log", "--format=%s"); got != "checkpoint\nfirst" {
		t.Fatalf("the commits are\n%s", got)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "M  theirs" {
		t.Errorf("after that: %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(repo, ".git", "mabuchii-commit.json*")); len(left) > 0 {
		t.Errorf("left are %v", left)
	}
}

func TestMabuchiiStopsDuringAHook(t *testing.T) {
	repo := killedDuringAHook(t, ":memory:")
	// Another run comes while git still goes on by itself.
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {})
	finished(t, repo)
}

func TestTheNextStartFinishesACommit(t *testing.T) {
	db := filepath.Join(t.TempDir(), "bright.db")
	repo := killedDuringAHook(t, db)
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := NewEngine(st, nil, nil)
	began := time.Now()
	run, err := st.List(t.Context(), domain.Query{Kind: "run"})
	if err != nil || len(run) != 1 {
		t.Fatalf("%v, %v", run, err)
	}
	says := func(want string) {
		t.Helper()
		rec, err := st.Get(t.Context(), run[0].Ref())
		if err != nil {
			t.Fatal(err)
		}
		log := ParseStepLogs(rec)[1]
		for _, text := range []string{log.Output, strings.Join(log.AttemptLog, "\n")} {
			if strings.Count(text, "Mabuchii was stopped during the commit of this step in ") != 1 || !strings.Contains(text, want) {
				t.Errorf("the step says %q, not %q", text, want)
			}
		}
	}
	e.FinishCommits()
	if took := time.Since(began); took > 500*time.Millisecond {
		t.Errorf("it held up the start for %s", took)
	}
	time.Sleep(200 * time.Millisecond)
	says("It finishes that when git is done there.")
	for range 500 {
		if len(openCommits(st)) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !e.StopCleanups(time.Second) {
		t.Error("it goes on after the stop")
	}
	finished(t, repo)
	says(", with mine.")
}

// unseenCommit makes the commit of a step whose end Mabuchii did not see: the index has the old text.
func unseenCommit(t *testing.T, top string) stepCommit {
	t.Helper()
	c := stepCommit{runner: defaultGitRunner, top: top, gitDir: gitIn(t, top, "rev-parse", "--absolute-git-dir")}
	old := c.head(t.Context())
	write(t, top, "mine", "two\n")
	gitIn(t, top, "commit", "-qam", "checkpoint")
	gitIn(t, top, "read-tree", old)
	if err := c.save(openCommit{Top: top, Old: old, Message: "checkpoint", Files: []string{"mine"}, Began: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAConflictOfTheOwnerIsLeftAlone(t *testing.T) {
	repo := newRepo(t)
	c := unseenCommit(t, repo)
	gitIn(t, repo, "reset", "-q", "--hard")
	write(t, repo, "mine", "three\n")
	gitIn(t, repo, "commit", "-qam", "later")
	_ = exec.Command("git", "-C", repo, "revert", "HEAD~1").Run()

	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	run := addRun(t, st)
	if _, err := st.Patch(t.Context(), run, map[string]any{"stepLogs": []StepResult{{ID: "check", Name: "Check"}}}); err != nil {
		t.Fatal(err)
	}
	r := filesOf(t, st, run)
	r.commitsFor("check")
	if _, err := r.remember(c); err != nil {
		t.Fatal(err)
	}
	for range 2 { // each start tries it once
		e := NewEngine(st, nil, nil)
		e.FinishCommits()
		e.cleanups.busy.Wait()
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "UU mine" || !c.isOpen() || len(openCommits(st)) != 1 {
		t.Errorf("the status is %q, noted %v and %v", got, c.isOpen(), openCommits(st))
	}
	rec, err := st.Get(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if out := ParseStepLogs(rec)[0].Output; strings.Count(out, "Mabuchii was stopped") != 1 || !strings.Contains(out, "a revert is not finished there.") {
		t.Errorf("the step says %q", out)
	}
	if err := r.begin(t.Context(), repo, false); err != nil {
		t.Errorf("a step that does not commit: %v", err)
	}
}

func TestOldTextThatTheOwnerBroughtBackStays(t *testing.T) {
	repo := newRepo(t)
	c := unseenCommit(t, repo)
	gitIn(t, repo, "checkout", "HEAD~1", "--", "mine")
	notes, err := c.finishEarlier(t.Context())
	if got := gitIn(t, repo, "status", "--porcelain"); err != nil || got != "M  mine" || !strings.Contains(strings.Join(notes, " "), "puts it back: mine.") {
		t.Errorf("the status is %q, %q, %v", got, notes, err)
	}
}

func TestACommitIsFinishedOnlyInItsOwnWorktree(t *testing.T) {
	for _, moved := range []bool{true, false} {
		repo := newRepo(t)
		wt, other := repo+"-made", repo+"-moved"
		gitIn(t, repo, "worktree", "add", "-q", "-b", "made", wt)
		c := unseenCommit(t, wt)
		if moved {
			gitIn(t, repo, "worktree", "move", wt, other)
		} else if err := os.Rename(wt, other); err != nil {
			t.Fatal(err)
		}
		// Another repo is at the old place, in the same state.
		gitIn(t, repo, "clone", "-q", "-b", "made", repo, wt)
		gitIn(t, wt, "read-tree", "HEAD~1")
		var says string
		if err := finishCommit(t.Context(), defaultGitRunner, c.place(), func(notes []string) { says = strings.Join(notes, " ") }); err != nil {
			t.Fatal(err)
		}
		if got := gitIn(t, wt, "status", "--porcelain"); got != "MM mine" {
			t.Errorf("moved %v: the other repo is now %q", moved, got)
		}
		want := "The worktree is not there any more"
		if moved {
			want = "Git made that commit in "
			if got := gitIn(t, other, "status", "--porcelain"); got != "" {
				t.Errorf("the worktree is %q", got)
			}
		}
		if !strings.Contains(says, want) {
			t.Errorf("moved %v: it says %q", moved, says)
		}
	}
}

func TestOnlyGitItselfCountsAsAtWork(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "")
	t.Setenv("MAB_NO_EXEC", "")
	top := filepath.Join(t.TempDir(), "caf\u00e9")
	if err := os.Mkdir(top, 0o755); err != nil {
		t.Fatal(err)
	}
	open := openCommit{Top: top, Message: "checkpoint"}
	shell := exec.Command("/bin/sh", "-c", "sleep 5; : /usr/bin/git -C "+top+" commit -m checkpoint")
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shell.Process.Kill(); _ = shell.Wait() }()
	if isRunning(open) {
		t.Error("a shell counts as git")
	}
	gitIn(t, top, "init", "-q")
	gitIn(t, top, "config", "user.name", "t")
	gitIn(t, top, "config", "user.email", "t@localhost")
	hook(t, top, "sleep 1")
	// It is begun as Mabuchii begins it, so that the settings the runner adds are in its words.
	started, ended := make(chan int, 1), make(chan error, 1)
	go func() {
		ctx := whenStarted(context.Background(), func(pid int) { started <- pid })
		_, err := defaultGitRunner(ctx, top, "commit", "--allow-empty", "-m", "checkpoint")
		ended <- err
	}()
	select {
	case <-started:
	case err := <-ended:
		t.Fatalf("git did not start: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	if !isRunning(open) {
		t.Error("git does not count")
	}
	if other := (openCommit{Top: top + "-other", Message: "checkpoint"}); isRunning(other) {
		t.Error("git in another folder counts")
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
	if isRunning(open) {
		t.Error("git that ended still counts")
	}
}

func TestAStopEndsTheWaitForGit(t *testing.T) {
	db := filepath.Join(t.TempDir(), "bright.db")
	killedDuringAHook(t, db)
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := NewEngine(st, nil, nil)
	e.FinishCommits()
	if !e.StopCleanups(700 * time.Millisecond) {
		t.Error("the stop waits for git")
	}
	if len(openCommits(st)) != 1 {
		t.Error("the next start does not know of it")
	}
}

func TestACommitWithoutAKnownProcessStaysNoted(t *testing.T) {
	repo := newRepo(t)
	c := stepCommit{runner: defaultGitRunner, top: repo, gitDir: filepath.Join(repo, ".git")}
	for _, began := range []time.Time{time.Now(), time.Now().Add(-commitLockWait - time.Minute)} {
		if err := c.save(openCommit{Old: c.head(t.Context()), Message: "checkpoint", Temp: "/mabuchii-step-none", Began: began}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.finishEarlier(t.Context()); err != nil {
			t.Fatal(err)
		}
		if young := time.Since(began) < commitLockWait; c.isOpen() != young {
			t.Errorf("begun %s ago: noted %v", time.Since(began), c.isOpen())
		}
	}
}

func TestTextThatIsOnlyStagedIsKept(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	hook(t, repo, "git add -u")
	write(t, repo, "old", "staged first\n")
	gitIn(t, repo, "add", "old")
	write(t, repo, "old", "and changed later\n")
	step(t, r, repo, func() {
		write(t, repo, "mine", "only staged\n")
		gitIn(t, repo, "add", "mine")
		write(t, repo, "mine", "one\n") // as it is committed
		write(t, repo, "made", "x\n")
	})
	notes := mustCommit(t, r, repo)
	if got := gitIn(t, repo, "show", ":mine"); got != "only staged" {
		t.Errorf("staged is %q", got)
	}
	for _, want := range []string{"That is 1 file: made.", "staged and not on disk: mine. They stay staged.", "hook of the repo put more into the commit of this step: old.", "the next commit there puts it back: old."} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes do not say %q:\n%s", want, notes)
		}
	}
}

func TestAConflictStopsOnlyStepsThatCommit(t *testing.T) {
	repo := newRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "side")
	write(t, repo, "mine", "side\n")
	gitIn(t, repo, "commit", "-qam", "side")
	gitIn(t, repo, "checkout", "-q", "main")
	write(t, repo, "mine", "main\n")
	gitIn(t, repo, "commit", "-qam", "main")
	_ = exec.Command("git", "-C", repo, "merge", "-q", "side").Run()
	st, run := newRun(t)
	r := filesOf(t, st, run)
	if err := r.begin(t.Context(), repo, true); err == nil || !strings.Contains(err.Error(), "merge conflict") {
		t.Errorf("a step that commits: %v", err)
	}
	if err := r.begin(t.Context(), repo, false); err != nil {
		t.Error(err)
	}
	r.waits(t.Context(), true)
	if err := r.end(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestWhatIsInOtherReposIsNamed(t *testing.T) {
	repo, part := newRepo(t), newRepo(t)
	gitIn(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", part, "part")
	gitIn(t, repo, "commit", "-qm", "part")
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {
		write(t, filepath.Join(repo, "part"), "mine", "two\n")
		gitIn(t, repo, "init", "-q", "inner")
		write(t, filepath.Join(repo, "inner"), "x", "x\n")
	})
	committed, notes, err := r.commit(t.Context(), repo, repo, "checkpoint")
	if text := strings.Join(notes, " "); committed || err != nil || !strings.Contains(text, "inner/. That is a git repo of its own.") || !strings.Contains(text, "inside the submodule part.") {
		t.Errorf("committed %v, %q, %v", committed, notes, err)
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
	if committed, _, err := r.commit(t.Context(), wt, wt, "checkpoint"); committed || err != nil {
		t.Fatalf("committed %v, %v", committed, err)
	}
	if _, err := st.Patch(t.Context(), rec.Ref(), map[string]any{"madeForRun": run.ID}); err != nil {
		t.Fatal(err)
	}
	step(t, r, wt, func() { write(t, wt, "mine", "two\n") })
	gitIn(t, wt, "checkout", "-q", "-b", "elsewhere")
	notes := mustCommit(t, r, wt)
	for _, want := range []string{"whoever changed it. That is 2 files: early, mine.", "was on made when the run came, and the commit is on elsewhere."} {
		if !strings.Contains(notes, want) {
			t.Errorf("the notes do not say %q:\n%s", want, notes)
		}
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
	if committed, _, err := r.commit(t.Context(), repo, repo, "checkpoint"); committed || err == nil || !strings.Contains(err.Error(), "no tests") {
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
				if _, _, err := r.commit(t.Context(), repo, repo, "checkpoint"); err != nil {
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
	write(t, repo, "between", "x\n")
	if committed, notes, err := r.commit(t.Context(), repo, repo, "checkpoint"); committed || err != nil || !strings.Contains(strings.Join(notes, " "), "right after: between.") {
		t.Errorf("with nothing to commit: %v, %q, %v", committed, notes, err)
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
	if committed, _, err := r.commit(t.Context(), repo, repo, "checkpoint"); committed || err != nil {
		t.Errorf("committed %v, %v", committed, err)
	}
	if got := gitIn(t, repo, "rev-list", "--count", "HEAD"); got != "1" {
		t.Errorf("there are %s commits", got)
	}
	if got := gitIn(t, repo, "show", ":mine"); got != "two" {
		t.Errorf("staged was the only copy of two, and now it is %q", got)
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
	if committed, _, err := r.commit(ctx, repo, repo, "checkpoint"); committed || err == nil {
		t.Errorf("committed %v, %v", committed, err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("it took %s to stop", took)
	}
	if locks, _ := filepath.Glob(filepath.Join(repo, ".git", "*.lock")); len(locks) != 1 { // that of Mabuchii
		t.Errorf("left are %v", locks)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "?? made" {
		t.Errorf("after that: %q", got)
	}
	hook(t, repo, "exit 0")
	mustCommit(t, r, repo)
}

// On a Mac the rename in the next test has git take another way, so this one is by itself.
func TestAFileThatBecameAFolderIsCommitted(t *testing.T) {
	repo := newRepo(t)
	st, run := newRun(t)
	r := filesOf(t, st, run)
	step(t, r, repo, func() {
		if err := errors.Join(os.Remove(filepath.Join(repo, "mine")), os.Mkdir(filepath.Join(repo, "mine"), 0o755)); err != nil {
			t.Fatal(err)
		}
		write(t, repo, "mine/inside", "new\n")
	})
	mustCommit(t, r, repo)
	if got := inCommit(t, repo); got != "D\tmine\nA\tmine/inside" {
		t.Errorf("the commit holds\n%s", got)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "" {
		t.Errorf("after the commit: %q", got)
	}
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
	if _, _, err := r.commit(t.Context(), repo, repo, "checkpoint"); err == nil || !strings.Contains(err.Error(), "git merge --abort") {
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
	if out := ParseStepLogs(run)[1].Output; !strings.Contains(out, "changed again since: both.") {
		t.Errorf("the output says %q", out)
	}
}

func TestTheCommitFollowsTheRunToItsWorktree(t *testing.T) {
	repo := newRepo(t)
	wt := repo + "-made"
	st, _ := newRun(t)
	steps := []map[string]any{{"id": "s1", "name": "Work", "kind": "record", "action": "test.work", "commitAfterStep": true}}
	if _, err := st.Create(t.Context(), "pipeline", "pipe-1", map[string]any{"title": "p", "cwd": repo, "useWorktree": false, "steps": steps}); err != nil {
		t.Fatal(err)
	}
	for _, own := range []bool{true, false} {
		e := NewEngine(st, nil, func(ctx context.Context, _ string, _ map[string]any) (any, error) {
			runs, err := st.List(ctx, domain.Query{Kind: "run"})
			if err != nil {
				return nil, err
			}
			i := slices.IndexFunc(runs, func(r domain.Record) bool { return r.StringProp("status") == "running" })
			if own {
				gitIn(t, repo, "worktree", "add", "-q", "-b", "made", wt)
				if _, err := st.Create(ctx, "worktree", "wt-1", map[string]any{"path": wt, "madeForRun": runs[i].ID, "status": "active"}); err != nil {
					return nil, err
				}
			}
			write(t, wt, "old", fmt.Sprintf("own %v\n", own))
			write(t, repo, "stays", "x\n")
			_, err = st.Patch(ctx, runs[i].Ref(), map[string]any{"worktreeId": "wt-1", "worktreePath": wt})
			return "done", err
		})
		run, err := e.Run(t.Context(), "pipe-1")
		if err != nil || run.StringProp("status") != "passed" {
			t.Fatalf("%v, %v", run.Props, err)
		}
		out := ParseStepLogs(run)[0].Output
		if !strings.Contains(out, "so the commit is made there") || !strings.Contains(out, "not committed: stays.") {
			t.Errorf("the output says %q", out)
		}
		// The second run comes to a worktree that another one has.
		if got := gitIn(t, wt, "show", "HEAD:old"); got != "own true" {
			t.Errorf("own %v: committed is %q", own, got)
		}
		if !own && !strings.Contains(out, "had changes when the run first looked here: old.") {
			t.Errorf("it does not say what is left: %q", out)
		}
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
