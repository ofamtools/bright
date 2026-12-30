package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestPanePickerShowsLiveStatusAndSortsActiveFirst(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	// Create stored panes — including a stale record whose SQLite runStatus still says "running"
	// even though no live PTY process is running in the multiplexer.
	for _, p := range []struct {
		id, title, runStatus string
	}{
		{"pane-01-stale", "Stale Old Session", "running"},
		{"pane-02-exited", "Closed Worker", "exited"},
		{"pane-03-idle", "Idle Agent", "idle"},
		{"pane-04-running", "Active Coder", "running"},
		{"pane-05-input", "Blocked Reviewer", "needs_input"},
	} {
		if _, err := h.st.Create(ctx, "pane", p.id, map[string]any{
			"title":     p.title,
			"harness":   "claude",
			"runStatus": p.runStatus,
		}); err != nil {
			t.Fatalf("create %s: %v", p.id, err)
		}
	}

	lm, ok := h.a.mux.(*mux.Multiplexer)
	if !ok {
		t.Fatalf("expected *mux.Multiplexer in test rig, got %T", h.a.mux)
	}

	// Spawn only the 3 actually-live panes in the multiplexer.
	cwd := t.TempDir()
	for _, live := range []struct {
		id, title, status string
	}{
		{"pane-03-idle", "Idle Agent", "idle"},
		{"pane-04-running", "Active Coder", "running"},
		{"pane-05-input", "Blocked Reviewer", "needs_input"},
	} {
		if _, err := lm.Spawn(mux.SpawnOptions{
			ID:      live.id,
			Title:   live.title,
			Harness: "claude",
			Command: "cat",
			Cwd:     cwd,
		}); err != nil {
			t.Fatalf("spawn %s: %v", live.id, err)
		}
		lm.SetAgentStatus(live.id, live.status)
	}
	t.Cleanup(func() {
		for _, id := range []string{"pane-03-idle", "pane-04-running", "pane-05-input"} {
			_ = lm.Close(id)
		}
	})

	items := h.a.referenceItems("pane", true)
	if len(items) < 5 {
		t.Fatalf("referenceItems(pane) count = %d, want >= 5 (%+v)", len(items), items)
	}

	// Live panes MUST sort at the very top in attention order:
	// needs_input -> running -> idle -> exited (including stale DB "running"!).
	wantTop := []string{"pane-05-input", "pane-04-running", "pane-03-idle"}
	for i, wantID := range wantTop {
		if items[i].ID != wantID {
			t.Fatalf("items[%d].ID = %q, want %q (full order: %+v)", i, items[i].ID, wantID, items)
		}
		if items[i].Dim {
			t.Errorf("live pane %q must not be Dim", items[i].ID)
		}
	}
	if !strings.Contains(items[0].Badge, "needs_input") || items[0].Color != "orange" {
		t.Errorf("items[0] badge/color = (%q, %q), want needs_input/orange", items[0].Badge, items[0].Color)
	}
	if !strings.Contains(items[1].Badge, "running") || items[1].Color != "amber" {
		t.Errorf("items[1] badge/color = (%q, %q), want running/amber", items[1].Badge, items[1].Color)
	}
	if !strings.Contains(items[2].Badge, "idle") {
		t.Errorf("items[2] badge = %q, want idle", items[2].Badge)
	}

	// Both dead panes (including pane-01-stale whose DB still said "running") must show exited & Dim
	// and appear strictly after all live panes.
	for _, deadID := range []string{"pane-01-stale", "pane-02-exited"} {
		idx := slices.IndexFunc(items, func(it picker.Item) bool { return it.ID == deadID })
		if idx < len(wantTop) {
			t.Fatalf("non-live pane %q sorted at index %d (want >= %d)", deadID, idx, len(wantTop))
		}
		if !strings.Contains(items[idx].Badge, "exited") || !items[idx].Dim {
			t.Errorf("non-live pane %q got badge=%q dim=%v, want exited + dim=true", deadID, items[idx].Badge, items[idx].Dim)
		}
	}
}

func TestReferencePickerDuckTypesStatusAcrossAllNouns(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	// Tasks (status)
	_, _ = h.st.Create(ctx, "task", "task-done-z", map[string]any{"title": "Finished Task", "status": "done"})
	_, _ = h.st.Create(ctx, "task", "task-wip-z", map[string]any{"title": "Active Task", "status": "in_progress"})
	taskItems := h.a.referenceItems("task", true)
	wipIdx := slices.IndexFunc(taskItems, func(it picker.Item) bool { return it.ID == "task-wip-z" })
	doneIdx := slices.IndexFunc(taskItems, func(it picker.Item) bool { return it.ID == "task-done-z" })
	if wipIdx < 0 || doneIdx < 0 || wipIdx > doneIdx {
		t.Fatalf("expected active task before done task: wipIdx=%d doneIdx=%d", wipIdx, doneIdx)
	}
	if !strings.Contains(taskItems[wipIdx].Badge, "in_progress") || taskItems[wipIdx].Dim {
		t.Errorf("active task item = %+v, want in_progress + Dim=false", taskItems[wipIdx])
	}
	if !strings.Contains(taskItems[doneIdx].Badge, "done") || !taskItems[doneIdx].Dim {
		t.Errorf("done task item = %+v, want done + Dim=true", taskItems[doneIdx])
	}

	// Lanes (laneStatus)
	_, _ = h.st.Create(ctx, "lane", "lane-rev-z", map[string]any{"title": "Review Lane", "laneStatus": "review"})
	laneItems := h.a.referenceItems("lane", true)
	laneIdx := slices.IndexFunc(laneItems, func(it picker.Item) bool { return it.ID == "lane-rev-z" })
	if laneIdx < 0 || !strings.Contains(laneItems[laneIdx].Badge, "review") || laneItems[laneIdx].Color != "cyan" {
		t.Errorf("lane duck-typed laneStatus failed: idx=%d items=%+v", laneIdx, laneItems)
	}

	// Queue entries (state)
	_, _ = h.st.Create(ctx, "queue_entry", "qe-wait-z", map[string]any{"title": "Waiting Branch", "state": "waits_for_you"})
	qeItems := h.a.referenceItems("queue_entry", true)
	qeIdx := slices.IndexFunc(qeItems, func(it picker.Item) bool { return it.ID == "qe-wait-z" })
	if qeIdx < 0 || !strings.Contains(qeItems[qeIdx].Badge, "waits_for_you") || qeItems[qeIdx].Color != "orange" {
		t.Errorf("queue_entry duck-typed state failed: idx=%d items=%+v", qeIdx, qeItems)
	}

	// Brand-new custom noun with zero kind-specific Go code — duck-typed automatically!
	_, _ = h.st.Create(ctx, "deployment", "dep-1", map[string]any{"title": "Prod Canary", "status": "running"})
	depItems := h.a.referenceItems("deployment", true)
	if len(depItems) != 1 || !strings.Contains(depItems[0].Badge, "running") || depItems[0].Color != "amber" {
		t.Errorf("custom noun duck-typed status failed: %+v", depItems)
	}

	// Dropdown status enrichment carries status into Detail for form.Dropdown.
	enrichDropdownStatusDetail("lane", laneItems)
	if !strings.Contains(laneItems[laneIdx].Detail, "review") {
		t.Errorf("expected dropdown Detail to carry duck-typed status badge, got %q", laneItems[laneIdx].Detail)
	}

	// All-record target picker carries duck-typed status too.
	all := h.a.allRecordTargetPickerItems()
	depAllIdx := slices.IndexFunc(all, func(it picker.Item) bool { return it.ID == "deployment:dep-1" })
	if depAllIdx < 0 || !strings.Contains(all[depAllIdx].Badge, "running") || !strings.Contains(all[depAllIdx].Detail, "deployment") {
		t.Errorf("allRecordTargetPickerItems deployment = idx:%d %+v", depAllIdx, all)
	}
}

func TestPaneSendActionInputShowsExitedWarningWhenNoLivePanes(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	_, _ = h.st.Create(ctx, "pane", "pane-dead-1", map[string]any{
		"title":     "Dead Pane",
		"harness":   "codex",
		"runStatus": "running",
	})

	if prompted := h.a.promptMissingInputsAndRun("pane.send", nil); !prompted {
		t.Fatal("expected promptMissingInputsAndRun=true for pane.send without id/text")
	}
	scr := h.screen()
	if !strings.Contains(scr, "exited") {
		t.Fatalf("expected exited status badge in pane.send picker:\n%s", scr)
	}
	if !strings.Contains(scr, "No live panes running") {
		t.Fatalf("expected warning notice when no live panes exist for pane.send:\n%s", scr)
	}
}
