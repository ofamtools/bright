package release

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestReleaseAutoLaneDoneAndRepairPaneCleanup(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()

	// 1. HandedIn transitions planned/running lanes to review and leaves done lanes alone.
	l.make("lane", "lane-planned", map[string]any{"title": "Planned", "laneStatus": "planned"})
	l.make("lane", "lane-running", map[string]any{"title": "Running", "laneStatus": "running"})
	l.make("lane", "lane-already-done", map[string]any{"title": "Done", "laneStatus": "done"})
	l.b.HandedIn(ctx, "lane-planned")
	l.b.HandedIn(ctx, "lane-running")
	l.b.HandedIn(ctx, "lane-already-done")
	for id, want := range map[string]string{
		"lane-planned":      "review",
		"lane-running":      "review",
		"lane-already-done": "done",
	} {
		rec, err := l.st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got := domain.LaneStatus(rec); got != want {
			t.Errorf("%s laneStatus = %q, want %q", id, got, want)
		}
	}

	// 2. Shipping a branch marks linked lanes done and stops + archives ONLY repair panes for that branch.
	l.make("lane", "lane-feat", map[string]any{"title": "Feature lane", "laneStatus": "review", "branch": "feat/ship-me"})
	l.make("lane", "lane-repair", map[string]any{"title": "Repair rebase conflict & release feat/ship-me", "laneStatus": "running", "branch": "feat/ship-me"})
	l.make("pane", "pane-user", map[string]any{"title": "My Feature Pane", "branch": "feat/ship-me", "runStatus": "running"})
	l.make("pane", "pane-rep-entry", map[string]any{"title": "Repair worker", "branch": "feat/ship-me", "runStatus": "running"})
	l.make("pane", "pane-rep-title", map[string]any{"title": "Repair rebase conflict & release feat/ship-me", "runStatus": "idle"})
	l.make("pane", "pane-rep-other", map[string]any{"title": "Repair v0.3.888", "branch": "repair/v0.3.888", "runStatus": "running"})

	l.make("run", "run-ship", map[string]any{"title": "Ship run", "pipelineId": "wash", "status": "running"})
	l.make("queue_entry", "entry-ship", map[string]any{
		"title":        "Ship feature",
		"queueId":      "basket",
		"branch":       "feat/ship-me",
		"readyCommit":  "abcdef1234567890",
		"state":        domain.EntryDone,
		"runId":        "run-ship",
		"laneId":       "lane-feat",
		"repairLaneId": "lane-repair",
		"repairPaneId": "pane-rep-entry",
	})

	var closedPanes []string
	l.b.SetPaneCloser(func(paneID string) error {
		closedPanes = append(closedPanes, paneID)
		return nil
	})

	l.b.Took(ctx, "basket", "run-ship", []string{"entry-ship"})
	commit := l.tag("v0.3.950", "Ship feature")
	l.b.Pushed(ctx, "run-ship", "shop", "v0.3.950", commit, "v0.3.950: Ship feature")

	// Linked lanes moved to done.
	for _, id := range []string{"lane-feat", "lane-repair"} {
		rec, err := l.st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got := domain.LaneStatus(rec); got != "done" {
			t.Errorf("%s laneStatus = %q, want done", id, got)
		}
	}

	// Repair panes for the shipped branch were closed and archived.
	slices.Sort(closedPanes)
	wantClosed := []string{"pane-rep-entry", "pane-rep-title"}
	if !slices.Equal(closedPanes, wantClosed) {
		t.Fatalf("closedPanes = %v, want %v", closedPanes, wantClosed)
	}
	for _, id := range wantClosed {
		rec, err := l.st.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if !rec.BoolProp("archived") || rec.StringProp("runStatus") != "archived" {
			t.Errorf("%s expected archived=true runStatus=archived, got archived=%v runStatus=%q", id, rec.BoolProp("archived"), rec.StringProp("runStatus"))
		}
	}

	// User non-repair pane and unrelated repair pane remain completely untouched!
	for _, id := range []string{"pane-user", "pane-rep-other"} {
		rec, err := l.st.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if rec.BoolProp("archived") || rec.StringProp("runStatus") != "running" {
			t.Errorf("%s must NOT be archived: archived=%v runStatus=%q", id, rec.BoolProp("archived"), rec.StringProp("runStatus"))
		}
	}
}

func TestReleaseAutoRepairPaneCleanupOptOut(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()

	_, err := l.st.Patch(ctx, domain.Ref{Kind: "setting", ID: SettingAutoCleanupMergedRepairPanes}, map[string]any{"value": false})
	if err != nil {
		t.Fatal(err)
	}
	l.make("lane", "lane-opt", map[string]any{"title": "Lane opt", "laneStatus": "review", "branch": "repair/v0.3.900"})
	l.make("pane", "pane-rep-opt", map[string]any{"title": "Repair v0.3.900", "branch": "repair/v0.3.900", "runStatus": "running"})

	var closed []string
	l.b.SetPaneCloser(func(paneID string) error {
		closed = append(closed, paneID)
		return nil
	})
	entry := domain.Record{
		Kind:  "queue_entry",
		ID:    "entry-opt",
		Props: map[string]any{"laneId": "lane-opt", "branch": "repair/v0.3.900"},
	}
	if err := l.b.finishShippedEntries(ctx, "v0.3.901", []domain.Record{entry}); err != nil {
		t.Fatalf("finishShippedEntries: %v", err)
	}
	if len(closed) != 0 {
		t.Fatalf("opt-out closed panes: %v", closed)
	}
	pane, _ := l.st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-rep-opt"})
	if pane.BoolProp("archived") {
		t.Errorf("opt-out should not archive pane-rep-opt")
	}
	lane, _ := l.st.Get(ctx, domain.Ref{Kind: "lane", ID: "lane-opt"})
	if got := domain.LaneStatus(lane); got != "done" {
		t.Errorf("lane-opt laneStatus = %q, want done even when repair pane auto-cleanup is off", got)
	}
}
