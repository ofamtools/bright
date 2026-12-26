package pipeline

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bright/internal/store"
)

func TestStepCommitTakesOnlyWhatTheStepChanged(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "theirs", "their work\n")
	write(t, repo, "their new", "x\n")
	write(t, repo, "both", "their part\n")
	gitIn(t, repo, "add", "theirs")

	step, err := BeginStepCommit(t.Context(), repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, repo, "mine", "two\n")
	write(t, repo, "made*", "new\n")
	write(t, repo, "both", "their part\nand mine\n")
	if err := os.Remove(filepath.Join(repo, "old")); err != nil {
		t.Fatal(err)
	}
	committed, left, err := step.Commit(t.Context(), "checkpoint")
	if err != nil || !committed || !slices.Equal(left, []string{"both"}) {
		t.Fatalf("committed %v, left %v, %v", committed, left, err)
	}
	if got := gitIn(t, repo, "show", "--name-status", "--format=", "HEAD"); got != "A\tmade*\nM\tmine\nD\told" {
		t.Errorf("the commit holds\n%s", got)
	}
	if got := gitIn(t, repo, "diff", "--cached", "--name-only"); got != "theirs" {
		t.Errorf("staged is now %q", got)
	}
}

func TestStepCommitObeysTheHookOfTheRepo(t *testing.T) {
	repo := newRepo(t)
	step, err := BeginStepCommit(t.Context(), repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	write(t, repo, "made", "new\n")
	write(t, filepath.Join(repo, ".git", "hooks"), "pre-commit", "#!/bin/sh\necho no tests >&2\nexit 1\n")
	if committed, _, err := step.Commit(t.Context(), "checkpoint"); committed || err == nil || !strings.Contains(err.Error(), "no tests") {
		t.Errorf("committed %v, %v", committed, err)
	}
	if got := gitIn(t, repo, "status", "--porcelain"); got != "?? made" {
		t.Errorf("after the refusal: %q", got)
	}
}

// A second try also commits what the first one changed, and the run says what was left out.
func TestRunCommitsAllTriesOfAStepAndSaysWhatItLeft(t *testing.T) {
	repo := newRepo(t)
	write(t, repo, "both", "their part\n")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	step := map[string]any{"id": "s1", "name": "Build", "kind": "shell", "command": "echo more >> both; test -e first || { touch first; exit 1; }; touch second", "commitAfterStep": true, "loopBackTo": "s1"}
	if _, err := st.Create(t.Context(), "pipeline", "pipe-1", map[string]any{"title": "p", "cwd": repo, "useWorktree": false, "steps": []map[string]any{step}}); err != nil {
		t.Fatal(err)
	}
	run, err := NewEngine(st, nil, nil).Run(t.Context(), "pipe-1")
	if err != nil || run.StringProp("status") != "passed" {
		t.Fatalf("%v, %v", run.Props, err)
	}
	if got := gitIn(t, repo, "show", "--name-only", "--format=", "HEAD"); got != "first\nsecond" {
		t.Errorf("the commit holds\n%s", got)
	}
	if out := ParseStepLogs(run)[0].Output; !strings.Contains(out, "Not in the commit of this step: both") {
		t.Errorf("the output says %q", out)
	}
}
