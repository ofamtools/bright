package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

type snapshotMux struct {
	recordingMux
	history   map[string]mux.PaneHistory
	snapshots map[string]string
}

func (m *snapshotMux) SnapshotHistory(id string) (mux.PaneHistory, error) {
	if h, ok := m.history[id]; ok {
		return h, nil
	}
	return mux.PaneHistory{}, nil
}

func (m *snapshotMux) SnapshotText(id string) (string, error) {
	return m.snapshots[id], nil
}

func newExtractTestEnv(t *testing.T) (*store.Store, *dispatch.Dispatcher, *snapshotMux) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	sm := &snapshotMux{
		history:   map[string]mux.PaneHistory{},
		snapshots: map[string]string{},
	}
	return st, dispatch.New(st, catalog.NewDefault(), sm, nil), sm
}

func TestPaneAndTurnContextExtractionIdempotent(t *testing.T) {
	ctx := context.Background()
	st, disp, sm := newExtractTestEnv(t)

	proj, err := st.Create(ctx, "project", "proj-ctx", map[string]any{"title": "Context Proj"})
	if err != nil {
		t.Fatal(err)
	}
	task, err := st.Create(ctx, "task", "task-ctx", map[string]any{"title": "Extract context", "projectId": proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	lane, err := st.Create(ctx, "lane", "lane-ctx", map[string]any{"title": "Extract lane", "taskId": task.ID, "projectId": proj.ID})
	if err != nil {
		t.Fatal(err)
	}
	pane, err := st.Create(ctx, "pane", "pane-ctx", map[string]any{
		"title": "Worker pane", "harness": "claude", "runStatus": "running",
		"taskId": task.ID, "laneId": lane.ID, "projectId": proj.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sm.panes = append(sm.panes, mux.PaneInfo{ID: pane.ID, Title: pane.Title(), Harness: "claude", Alive: true})
	sm.history[pane.ID] = mux.PaneHistory{
		Lines: []string{
			"$ go test ./internal/dispatch",
			"Opened https://github.com/ofamtools/mabuchii/pull/42 and https://docs.example.com/guide",
			"Listening on http://localhost:4321",
			"[main 1234abcd] Add context extraction",
			"Edited internal/dispatch/context_extract.go:42",
		},
	}
	turn, err := st.Create(ctx, "turn", "turn-ctx", map[string]any{
		"title": "Turn 1", "paneId": pane.ID, "taskId": task.ID, "laneId": lane.ID, "projectId": proj.ID,
		"prompt":   "Check https://docs.example.com/guide and internal/dispatch/context_extract.go",
		"response": "```go\nfunc hello() string { return \"world\" }\n```",
	})
	if err != nil {
		t.Fatal(err)
	}

	res1, err := disp.Execute(ctx, "pane.extract_context", map[string]any{"id": pane.ID})
	if err != nil {
		t.Fatalf("pane.extract_context: %v", err)
	}
	out1 := res1.Data.(map[string]any)
	created1 := out1["createdCount"].(int)
	if created1 < 5 {
		t.Fatalf("expected >= 5 extracted context items (PR, service, link, file, snippet, cmd, commit), got %d (%+v)", created1, out1)
	}

	// Verify idempotency: running again creates zero duplicates.
	res2, err := disp.Execute(ctx, "pane.extract_context", map[string]any{"id": pane.ID})
	if err != nil {
		t.Fatalf("pane.extract_context repeat: %v", err)
	}
	out2 := res2.Data.(map[string]any)
	if out2["createdCount"].(int) != 0 {
		t.Fatalf("expected 0 newly created items on repeat extraction, got %d", out2["createdCount"].(int))
	}
	if out2["reusedCount"].(int) != created1 {
		t.Fatalf("expected %d reused items, got %d", created1, out2["reusedCount"].(int))
	}

	// Verify turn.extract_context reuses already-extracted items and links turnId/relations.
	resTurn, err := disp.Execute(ctx, "turn.extract_context", map[string]any{"id": turn.ID})
	if err != nil {
		t.Fatalf("turn.extract_context: %v", err)
	}
	outTurn := resTurn.Data.(map[string]any)
	if outTurn["createdCount"].(int) != 0 || outTurn["reusedCount"].(int) < 2 {
		t.Fatalf("expected turn.extract_context to deduplicate against pane items, got %+v", outTurn)
	}

	// Verify turn.extract_pane_context falls back to produced_by relation when paneId prop is blank.
	orphanTurn, err := st.Create(ctx, "turn", "turn-rel", map[string]any{"title": "Rel turn", "prompt": "check"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, pane.Ref(), "produced_by", orphanTurn.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	resTP, err := disp.Execute(ctx, "turn.extract_pane_context", map[string]any{"id": orphanTurn.ID})
	if err != nil {
		t.Fatalf("turn.extract_pane_context: %v", err)
	}
	outTP := resTP.Data.(map[string]any)
	if outTP["paneId"] != pane.ID || outTP["turnId"] != orphanTurn.ID {
		t.Fatalf("expected paneId=%s turnId=%s, got %+v", pane.ID, orphanTurn.ID, outTP)
	}

	// Verify bidirectional relations on extracted context items.
	items, err := st.List(ctx, domain.Query{Kind: "context"})
	if err != nil || len(items) == 0 {
		t.Fatalf("expected persisted context items, got len=%d err=%v", len(items), err)
	}
	rels, err := st.Related(ctx, items[0].Ref(), "")
	if err != nil {
		t.Fatal(err)
	}
	var edges []string
	for _, r := range rels {
		edges = append(edges, r.Edge)
	}
	joined := strings.Join(edges, ",")
	for _, want := range []string{"derived_from", "captured", "has_artifact", "in_project"} {
		if !strings.Contains(joined, want) {
			t.Errorf("context %s missing expected relation edge %q (have: %s)", items[0].ID, want, joined)
		}
	}
}
