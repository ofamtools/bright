package stopidle

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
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

func TestStopIdlePanesFilteringDryRunAndSingleUndo(t *testing.T) {
	ctx := store.ByUser(context.Background())
	st := openTestStore(t)
	old := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	fresh := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)

	mustCreate := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Create(ctx, kind, id, props); err != nil {
			t.Fatalf("create %s:%s: %v", kind, id, err)
		}
	}

	mustCreate("pane", "p-idle-1", map[string]any{"title": "Idle One", "runStatus": "idle", "lastWorkAt": old})
	mustCreate("pane", "p-idle-2", map[string]any{"title": "Idle Two", "runStatus": "exited", "lastWorkAt": old})
	mustCreate("pane", "p-running", map[string]any{"title": "Running", "runStatus": "running", "lastWorkAt": old})
	mustCreate("pane", "p-needs", map[string]any{"title": "Waiting", "runStatus": "needs_input", "lastWorkAt": old})
	mustCreate("pane", "p-recent", map[string]any{"title": "Recent", "runStatus": "idle", "lastWorkAt": fresh})
	mustCreate("pane", "p-pinned", map[string]any{"title": "Pinned", "runStatus": "idle", "lastWorkAt": old, "pinned": true})
	mustCreate("pane", "p-starred", map[string]any{"title": "Starred", "runStatus": "idle", "lastWorkAt": old, "starred": true})
	mustCreate("pane", "p-in-run", map[string]any{"title": "Pipeline Pane", "runStatus": "idle", "lastWorkAt": old})
	mustCreate("run", "r-active", map[string]any{"title": "Active Run", "status": "running", "paneId": "p-in-run"})
	mustCreate("pane", "p-open-turn", map[string]any{"title": "Open Turn Pane", "runStatus": "idle", "lastWorkAt": old})
	mustCreate("turn", "tr-open", map[string]any{"paneId": "p-open-turn", "status": "working", "textState": domain.TextOpen})

	// Dry run previews exact idle candidates without archiving.
	msg, dryOut, err := StopIdlePanes(ctx, st, nil, map[string]any{"window": "10m", "dryRun": true})
	if err != nil {
		t.Fatalf("dryRun: %v", err)
	}
	if !dryOut.DryRun || dryOut.ArchivedCount != 2 || !strings.Contains(msg, "Dry run, would: Clear 2 panes from the Agents page") {
		t.Fatalf("dryRun outcome = %+v msg=%q", dryOut, msg)
	}

	// Real run archives only p-idle-1 and p-idle-2 atomically.
	_, out, err := StopIdlePanes(ctx, st, nil, map[string]any{"window": "10m"})
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	slices.Sort(out.ArchivedIDs)
	if !slices.Equal(out.ArchivedIDs, []string{"p-idle-1", "p-idle-2"}) {
		t.Fatalf("archived = %v, want [p-idle-1 p-idle-2]", out.ArchivedIDs)
	}
	if out.SkippedProtected != 2 {
		t.Fatalf("skippedProtected = %d, want 2", out.SkippedProtected)
	}

	// Single undo restores both archived panes.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	for _, id := range []string{"p-idle-1", "p-idle-2"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("pane %s should be restored after undo: rec=%+v err=%v", id, rec, err)
		}
	}
}

type listMux struct {
	mux.Backend
	panes  []mux.PaneInfo
	closed []string
}

func (m *listMux) List() []mux.PaneInfo { return m.panes }
func (m *listMux) Close(id string) error {
	m.closed = append(m.closed, id)
	return nil
}

func TestStopIdlePanesClosesOnlyListedPanesNotInUse(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	old := time.Now().Add(-2 * time.Hour)
	m := &listMux{panes: []mux.PaneInfo{
		{ID: "p-fresh", Alive: true, Status: "idle", StartedAt: time.Now().Add(-5 * time.Second)},
		{ID: "p-draft", Alive: true, Status: "idle", StartedAt: old, Unsent: "half a prompt"},
		{ID: "p-idle", Alive: true, Status: "idle", StartedAt: old},
		{ID: "p-exited", Status: "exited", StartedAt: old},
	}}
	for _, id := range []string{"p-fresh", "p-draft", "p-idle", "p-exited", "p-record-only"} {
		if _, err := st.Create(ctx, "pane", id, map[string]any{"title": id, "runStatus": "idle"}); err != nil {
			t.Fatal(err)
		}
	}
	msg, out, err := StopIdlePanes(ctx, st, m, map[string]any{"window": "10m"})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out.ArchivedIDs)
	slices.Sort(m.closed)
	if !slices.Equal(out.ArchivedIDs, []string{"p-exited", "p-idle", "p-record-only"}) || out.SkippedActive != 2 {
		t.Fatalf("archived %v, skipped %d; want the three idle panes and 2 skipped", out.ArchivedIDs, out.SkippedActive)
	}
	if !slices.Equal(m.closed, []string{"p-exited", "p-idle"}) || out.ClosedLiveCount != 1 {
		t.Fatalf("closed %v, %d of them live; want p-exited and p-idle, 1 live", m.closed, out.ClosedLiveCount)
	}
	reasons := map[string]string{}
	for _, k := range out.Kept {
		reasons[k.ID] = k.Reason
	}
	want := map[string]string{"p-fresh": "was started within the last 10m", "p-draft": "has unsent text"}
	if !maps.Equal(reasons, want) {
		t.Fatalf("kept %v, want %v", reasons, want)
	}
	if !strings.HasPrefix(msg, "Stopped 1 program and cleared 3 panes from the Agents page") ||
		!strings.Contains(msg, "Kept 2 running: ") || !strings.Contains(msg, "p-draft (has unsent text)") {
		t.Fatalf("message = %q", msg)
	}
}
