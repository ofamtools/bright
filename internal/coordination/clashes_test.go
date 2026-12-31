package coordination

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestDetectWorktreeClashes(t *testing.T) {
	wt := func(id, repo, branch string, files []string, extra map[string]any) domain.Record {
		props := map[string]any{
			"repoId":       repo,
			"branch":       branch,
			"changedFiles": files,
		}
		for k, v := range extra {
			props[k] = v
		}
		return domain.Record{Kind: "worktree", ID: id, Props: props}
	}
	lane := func(id, wtID, branch, status string, extra map[string]any) domain.Record {
		props := map[string]any{
			"worktreeId": wtID,
			"branch":     branch,
			"laneStatus": status,
		}
		for k, v := range extra {
			props[k] = v
		}
		return domain.Record{Kind: "lane", ID: id, Props: props}
	}

	worktrees := []domain.Record{
		wt("wt-a", "repo-1", "feat/alpha", []string{"internal/a.go", "internal/shared.go"}, nil),
		wt("wt-b", "repo-1", "feat/beta", []string{"internal/shared.go", "internal/b.go"}, nil),
		// Ignored: merged worktree
		wt("wt-merged", "repo-1", "feat/merged", []string{"internal/shared.go"}, map[string]any{"merged": true}),
		// Ignored: main branch checkout
		wt("wt-main", "repo-1", "main", []string{"internal/shared.go"}, map[string]any{"mainCheckout": true}),
		// Ignored: linked lane is done
		wt("wt-done-lane", "repo-1", "feat/done", []string{"internal/shared.go"}, nil),
		// Ignored: archived worktree
		wt("wt-arch", "repo-1", "feat/arch", []string{"internal/shared.go"}, map[string]any{"archived": true}),
		// Ignored: different repo
		wt("wt-other-repo", "repo-2", "feat/other", []string{"internal/shared.go"}, nil),
	}
	lanes := []domain.Record{
		lane("lane-a", "wt-a", "feat/alpha", "running", map[string]any{"paneId": "pane-a", "orchestratorPaneId": "pane-orch"}),
		lane("lane-b", "wt-b", "feat/beta", "review", map[string]any{"paneId": "pane-b"}),
		lane("lane-done", "wt-done-lane", "feat/done", "done", map[string]any{"paneId": "pane-done"}),
	}

	clashes := DetectWorktreeClashes(worktrees, lanes)
	if len(clashes) != 1 {
		t.Fatalf("got %d clashes, want 1: %+v", len(clashes), clashes)
	}
	c := clashes[0]
	if c.RepoID != "repo-1" || c.WorktreeAID != "wt-a" || c.WorktreeBID != "wt-b" {
		t.Fatalf("unexpected clash pair: %+v", c)
	}
	if !slices.Equal(c.Files, []string{"internal/shared.go"}) {
		t.Fatalf("got files %v, want [internal/shared.go]", c.Files)
	}
	if c.LaneAID != "lane-a" || c.PaneAID != "pane-a" || c.OrchestratorAID != "pane-orch" || c.PaneBID != "pane-b" {
		t.Fatalf("unexpected lane/pane metadata: %+v", c)
	}

	// Verify deduplication across (worktreeA, worktreeB, file) regardless of order.
	if ClashDedupeKey("wt-a", "wt-b", "internal/shared.go") != ClashDedupeKey("wt-b", "wt-a", "internal/shared.go") {
		t.Fatalf("ClashDedupeKey must be symmetric")
	}
	seen := map[string]bool{}
	first := FilterNewClashFiles(c, seen)
	if !slices.Equal(first, []string{"internal/shared.go"}) {
		t.Fatalf("first FilterNewClashFiles = %v, want [internal/shared.go]", first)
	}
	second := FilterNewClashFiles(c, seen)
	if len(second) != 0 {
		t.Fatalf("second FilterNewClashFiles = %v, want empty (deduplicated)", second)
	}
	// Adding a brand new colliding file notifies ONLY the newly colliding file.
	c.Files = []string{"internal/shared.go", "internal/new_clash.go"}
	third := FilterNewClashFiles(c, seen)
	if !slices.Equal(third, []string{"internal/new_clash.go"}) {
		t.Fatalf("third FilterNewClashFiles = %v, want [internal/new_clash.go]", third)
	}
}
