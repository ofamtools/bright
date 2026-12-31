package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openSummaryTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st
}

func setSummarySetting(t *testing.T, st *store.Store, id string, val any) {
	t.Helper()
	if _, err := st.Upsert(context.Background(), "setting", id, map[string]any{
		"title": id, "value": val, "category": "summary",
	}); err != nil {
		t.Fatalf("upsert setting %s: %v", id, err)
	}
}

// agentTurn is a finished turn whose texts the agent itself gave.
func agentTurn(props map[string]any) map[string]any {
	for key, value := range map[string]any{"harness": "claude", "textState": "whole", "promptSource": "hook", "captureSource": "hook"} {
		if _, has := props[key]; !has {
			props[key] = value
		}
	}
	return props
}

func TestSummaryLaneScopeAndRefreshAction(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	setSummarySetting(t, st, "summary.mode", "heuristic")
	setSummarySetting(t, st, "summary.auto_tag", true)

	proj, _ := st.Create(ctx, "project", "proj-lane", map[string]any{"title": "Mabuchii"})
	tk, _ := st.Create(ctx, "task", "task-lane", map[string]any{"title": "Lane Summarizer", "projectId": proj.ID, "status": "in_progress"})
	lane, _ := st.Create(ctx, "lane", "lane-1", map[string]any{
		"title": "Wave 5 Auto-Tagger", "laneStatus": "running", "wave": "5", "branch": "feat/lane-sum", "projectId": proj.ID,
	})
	_, _ = st.Create(ctx, "lane", "lane-1a", map[string]any{
		"title": "Sub-lane Tests", "laneStatus": "done", "parentId": lane.ID,
	})
	pane, _ := st.Create(ctx, "pane", "pane-lane", map[string]any{"title": "Lane Worker", "taskId": tk.ID, "runStatus": "running"})
	_, _ = st.Create(ctx, "turn", "turn-lane", agentTurn(map[string]any{
		"prompt": "Fix navigation keymap bug in lane", "response": "Fixed navigation bug", "paneId": pane.ID, "taskId": tk.ID, "status": "done", "unread": true,
	}))
	_, _ = st.Relate(ctx, lane.Ref(), "track", tk.Ref(), nil)
	_, _ = st.Relate(ctx, lane.Ref(), "claim", pane.Ref(), nil)

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)

	actionRes, err := disp.Execute(ctx, "summary.refresh", map[string]any{"laneId": lane.ID})
	if err != nil {
		t.Fatalf("summary.refresh laneId failed: %v", err)
	}
	rep, ok := actionRes.Data.(domain.Record)
	if !ok || rep.StringProp("scope") != domain.SummaryScopeLane || rep.StringProp("targetRef") != "lane:lane-1" {
		t.Fatalf("unexpected lane summary report: %+v", actionRes.Data)
	}
	body := rep.StringProp("body")
	for _, want := range []string{"Wave 5 Auto-Tagger", "(wave 5)", "1/1 done", "Lane Summarizer", "Lane Worker", "Fix navigation keymap bug in lane"} {
		if !strings.Contains(body, want) {
			t.Fatalf("lane summary report body missing %q:\n%s", want, body)
		}
	}
	gotLane, _ := st.Get(ctx, lane.Ref())
	if !gotLane.HasTag("navigation") && !gotLane.HasTag("bug") && !gotLane.HasTag("summary") {
		t.Fatalf("expected heuristic semantic tags on lane, got %v", gotLane.Tags())
	}
	if strings.TrimSpace(gotLane.StringProp("summary")) == "" {
		t.Fatalf("expected empty lane.summary to be populated on lane refresh")
	}

	// Verify summary.refresh action supports paneId scope via dispatcher.
	paneRes, err := disp.Execute(ctx, "summary.refresh", map[string]any{"paneId": pane.ID})
	if err != nil || paneRes.Data == nil {
		t.Fatalf("summary.refresh paneId failed: res=%+v err=%v", paneRes, err)
	}
}
