package signals

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/setup"
	"ofam.dev/mabuchii/internal/store"
)

func TestTurnGitTrackingClashMailAndPrimeClaims(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	mustCreate := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Create(ctx, kind, id, props); err != nil {
			t.Fatalf("create %s:%s: %v", kind, id, err)
		}
	}

	mustCreate("repo", "repo-1", map[string]any{"title": "mabuchii", "path": "/tmp/repo-1", "defaultBranch": "main"})
	mustCreate("worktree", "wt-a", map[string]any{"title": "wt-a", "repoId": "repo-1", "path": "/tmp/repo-1-a", "branch": "feat/alpha"})
	mustCreate("worktree", "wt-b", map[string]any{
		"title":        "wt-b",
		"repoId":       "repo-1",
		"path":         "/tmp/repo-1-b",
		"branch":       "feat/beta",
		"changedFiles": []string{"internal/shared.go", "internal/beta.go"},
	})
	mustCreate("lane", "lane-a", map[string]any{
		"title":              "Lane Alpha",
		"laneStatus":         "running",
		"worktreeId":         "wt-a",
		"branch":             "feat/alpha",
		"paneId":             "pane-a",
		"orchestratorPaneId": "pane-orch",
	})
	mustCreate("lane", "lane-b", map[string]any{
		"title":      "Lane Beta",
		"laneStatus": "running",
		"worktreeId": "wt-b",
		"branch":     "feat/beta",
		"paneId":     "pane-b",
	})
	mustCreate("pane", "pane-a", map[string]any{"title": "Pane Alpha", "harness": "claude", "worktreeId": "wt-a", "laneId": "lane-a", "runStatus": "running"})
	mustCreate("pane", "pane-b", map[string]any{"title": "Pane Beta", "harness": "claude", "worktreeId": "wt-b", "laneId": "lane-b", "runStatus": "running"})
	mustCreate("pane", "pane-orch", map[string]any{"title": "Orchestrator", "harness": "claude", "runStatus": "running"})
	mustCreate("turn", "turn-a1", map[string]any{"title": "Edit shared", "paneId": "pane-a", "status": "working", "prompt": "edit shared"})

	ext := NewExtractor(st)
	ext.SetTurnGitReader(func(_ context.Context, wtPath, defaultBranch string, merged bool) ([]string, string, error) {
		if wtPath != "/tmp/repo-1-a" || defaultBranch != "main" || merged {
			t.Errorf("unexpected git reader args: path=%q default=%q merged=%v", wtPath, defaultBranch, merged)
		}
		return []string{"internal/shared.go", "internal/alpha.go"}, "deadbeef1234567890", nil
	})

	ext.IngestHook(ctx, HookEvent{
		PaneID:   "pane-a",
		Event:    "turn_end",
		State:    "done",
		Response: "Updated alpha and shared.",
	})

	// 1. Verify turn.touchedFiles, worktree.changedFiles, worktree.headCommit, and lane.files.
	tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "turn-a1"})
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := []string{"internal/alpha.go", "internal/shared.go"}
	if got := domain.RecordStringSlice(tr.Props["touchedFiles"]); !slices.Equal(got, wantFiles) {
		t.Fatalf("turn.touchedFiles = %v, want %v", got, wantFiles)
	}
	wtA, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: "wt-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := domain.RecordStringSlice(wtA.Props["changedFiles"]); !slices.Equal(got, wantFiles) {
		t.Fatalf("worktree.changedFiles = %v, want %v", got, wantFiles)
	}
	if got := wtA.StringProp("headCommit"); got != "deadbeef1234567890" {
		t.Fatalf("worktree.headCommit = %q, want deadbeef1234567890", got)
	}
	laneA, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: "lane-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := laneA.StringProp("files"); got != "internal/alpha.go, internal/shared.go" {
		t.Fatalf("lane.files = %q, want %q", got, "internal/alpha.go, internal/shared.go")
	}

	// 2. Verify clash mail sent to pane-a, pane-b, and pane-orch.
	msgs, err := st.List(ctx, domain.Query{Kind: "message"})
	if err != nil {
		t.Fatal(err)
	}
	recipients := map[string]string{}
	for _, m := range msgs {
		recipients[m.StringProp("paneId")] = m.StringProp("text")
	}
	for _, wantPane := range []string{"pane-a", "pane-b", "pane-orch"} {
		body, ok := recipients[wantPane]
		if !ok {
			t.Fatalf("expected clash message for %s, got recipients %v", wantPane, recipients)
		}
		if !strings.Contains(body, "internal/shared.go") {
			t.Errorf("clash message for %s missing colliding file: %q", wantPane, body)
		}
	}
	if !strings.Contains(recipients["pane-a"], "feat/beta") {
		t.Errorf("pane-a clash message should name sibling branch feat/beta: %q", recipients["pane-a"])
	}
	if !strings.Contains(recipients["pane-b"], "feat/alpha") {
		t.Errorf("pane-b clash message should name sibling branch feat/alpha: %q", recipients["pane-b"])
	}

	// 3. Re-triggering turn_end with the exact same overlapping file must NOT duplicate messages.
	ext.IngestHook(ctx, HookEvent{
		PaneID:   "pane-a",
		Event:    "turn_end",
		State:    "done",
		Response: "Second turn with same files.",
	})
	msgsAfter, _ := st.List(ctx, domain.Query{Kind: "message"})
	if len(msgsAfter) != len(msgs) {
		t.Fatalf("duplicate clash messages created: got %d, want %d", len(msgsAfter), len(msgs))
	}

	// 4. Verify zero-cost FormatPrimeFor renders Active Repo File Claims from SQLite for sibling worktrees only.
	primeOut := setup.FormatPrimeFor(ctx, st, "pane-a", "", "")
	if !strings.Contains(primeOut, "## Active Repo File Claims") {
		t.Fatalf("FormatPrimeFor missing Active Repo File Claims section:\n%s", primeOut)
	}
	if !strings.Contains(primeOut, "feat/beta") || !strings.Contains(primeOut, "internal/beta.go") {
		t.Fatalf("FormatPrimeFor missing sibling worktree claim:\n%s", primeOut)
	}
	// Own worktree wt-a should not be listed under sibling claims.
	claimsIdx := strings.Index(primeOut, "## Active Repo File Claims")
	nextSec := strings.Index(primeOut[claimsIdx+1:], "\n## ")
	claimsBlock := primeOut[claimsIdx:]
	if nextSec > 0 {
		claimsBlock = primeOut[claimsIdx : claimsIdx+1+nextSec]
	}
	if strings.Contains(claimsBlock, "wt-a") {
		t.Fatalf("Active Repo File Claims should exclude current pane worktree wt-a:\n%s", claimsBlock)
	}
}

func TestTurnGitTrackingRealRepoAndOptOut(t *testing.T) {
	ctx := t.Context()
	repoDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")
	runGit("checkout", "-b", "feat/real-git")
	if err := os.WriteFile(filepath.Join(repoDir, "new_feature.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	_, _ = st.Create(ctx, "repo", "repo-real", map[string]any{"title": "real", "path": repoDir, "defaultBranch": "main"})
	_, _ = st.Create(ctx, "worktree", "wt-real", map[string]any{"title": "wt-real", "repoId": "repo-real", "path": repoDir, "branch": "feat/real-git"})
	_, _ = st.Create(ctx, "lane", "lane-real", map[string]any{"title": "Real Lane", "laneStatus": "running", "worktreeId": "wt-real"})
	_, _ = st.Create(ctx, "pane", "pane-real", map[string]any{"title": "Real Pane", "worktreeId": "wt-real", "laneId": "lane-real", "runStatus": "running"})
	_, _ = st.Create(ctx, "turn", "turn-real", map[string]any{"title": "Work", "paneId": "pane-real", "status": "done"})

	ext := NewExtractor(st)
	ext.TrackTurnGit(ctx, "pane-real", "turn-real", "lane-real")

	wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: "wt-real"})
	if err != nil {
		t.Fatal(err)
	}
	if got := domain.RecordStringSlice(wt.Props["changedFiles"]); !slices.Equal(got, []string{"new_feature.go"}) {
		t.Fatalf("real repo worktree.changedFiles = %v, want [new_feature.go]", got)
	}
	if wt.StringProp("headCommit") == "" {
		t.Fatalf("real repo worktree.headCommit was empty")
	}

	// Verify opt-out disables tracking cleanly.
	_, err = st.Patch(ctx, domain.Ref{Kind: "setting", ID: SettingTrackTurnGit}, map[string]any{"value": false})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "ignored_when_off.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ext.TrackTurnGit(ctx, "pane-real", "turn-real", "lane-real")
	wtAfter, _ := st.Get(ctx, domain.Ref{Kind: "worktree", ID: "wt-real"})
	if got := domain.RecordStringSlice(wtAfter.Props["changedFiles"]); !slices.Equal(got, []string{"new_feature.go"}) {
		t.Fatalf("opt-out failed: worktree.changedFiles updated to %v", got)
	}
}
