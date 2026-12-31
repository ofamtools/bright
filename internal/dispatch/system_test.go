package dispatch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// Right before a worktree goes, git says what is checked out there. The record can be old.
func TestAWorktreeWithNewWorkStays(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "0")
	repo, tree := filepath.Join(t.TempDir(), "repo"), filepath.Join(t.TempDir(), "tree")
	git := func(dir string, args ...string) {
		t.Helper()
		args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git(".", "init", "-qb", "main", repo)
	git(repo, "commit", "-q", "--allow-empty", "-m", "one")
	git(repo, "worktree", "add", "-qb", "work", tree)
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec, err := st.Create(t.Context(), "worktree", "wt", map[string]any{"path": tree, "branch": "work", "baseBranch": "main"})
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		err := headLanded(t.Context(), st, rec.ID, repo, domain.WorkTree{Path: tree, Branch: "work"})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	check("")
	// The owner's git may leave new files out. They still keep the worktree.
	git(repo, "config", "status.showUntrackedFiles", "no")
	note := filepath.Join(tree, "note.txt")
	old := time.Now().Add(-time.Hour) // a fresh file means that somebody is there
	if err := errors.Join(os.WriteFile(note, []byte("mine"), 0o600), os.Chtimes(note, old, old)); err != nil {
		t.Fatal(err)
	}
	if _, err := pipeline.CleanupWorktreeNow(t.Context(), st, rec.ID, false); err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Errorf("a worktree with a new file was not refused: %v", err)
	}
	if _, err := os.Stat(note); err != nil {
		t.Fatal(err)
	}
	git(tree, "commit", "-q", "--allow-empty", "-m", "two")
	check("not in main")
	git(tree, "checkout", "-q", "--detach", "main")
	check("no branch")
}

// A pane can have subagents that work in worktrees it is not linked to.
func TestAMergedWorktreeStaysWhileASubagentWorksInIt(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "0")
	dir := t.TempDir()
	repo, tree := filepath.Join(dir, "repo"), filepath.Join(dir, "tree")
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "-qb", "main", repo)
	git("-C", repo, "commit", "-q", "--allow-empty", "-m", "one")
	git("-C", repo, "worktree", "add", "-qb", "work", tree)
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	talk := filepath.Join(dir, "talk.jsonl")
	helper := filepath.Join(dir, "talk", "subagents", "agent-1")
	call := func(ago time.Duration) {
		t.Helper()
		line := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"content":[{"type":"tool_use","id":"1","name":"Bash","input":{"command":"cd %s && make"}}]}}`, time.Now().Add(-ago).UTC().Format(time.RFC3339), tree)
		if err := errors.Join(os.MkdirAll(filepath.Dir(helper), 0o755), os.WriteFile(talk, nil, 0o600),
			os.WriteFile(helper+".meta.json", []byte(`{"description":"Build the cart"}`), 0o600), os.WriteFile(helper+".jsonl", []byte(line+"\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct {
		kind  string
		props map[string]any
	}{
		{"repo", map[string]any{"title": "shop", "path": repo, "defaultBranch": "main"}},
		{"worktree", map[string]any{"title": "work", "path": tree, "branch": "work", "baseBranch": "main", "repoId": "repo", "status": "active", "merged": true}},
		{"pane", map[string]any{"title": "claude", "runStatus": "running"}},
		{"turn", map[string]any{"paneId": "pane", "status": "working", "harness": "claude", "transcriptPath": talk}},
	} {
		if _, err := st.Create(t.Context(), r.kind, r.kind, r.props); err != nil {
			t.Fatal(err)
		}
	}
	const who = "claude › Build the cart, at work for 2m"
	call(2 * time.Minute)
	d := New(st, catalog.NewDefault(), nil, nil)
	places, busy, err := d.systemTrees(t.Context())
	if err != nil || len(places) != 0 || busy["worktree-worktree"] != who {
		t.Errorf("offered: %v, at work: %v, %v", places, busy, err)
	}
	for _, force := range []bool{false, true} {
		if _, err := d.Execute(t.Context(), "worktree.cleanup", map[string]any{"id": "worktree", "force": force}); err == nil || !strings.Contains(err.Error(), who) {
			t.Errorf("cleanup with force %v says %v", force, err)
		}
	}
	if _, err := os.Stat(tree); err != nil {
		t.Fatal(err)
	}

	call(time.Hour) // long quiet
	d = New(st, catalog.NewDefault(), nil, nil)
	if places, _, err = d.systemTrees(t.Context()); err != nil || len(places) != 1 {
		t.Errorf("offered later: %v, %v", places, err)
	}
	if _, err := d.Execute(t.Context(), "worktree.cleanup", map[string]any{"id": "worktree"}); err != nil {
		t.Error(err)
	}
}
