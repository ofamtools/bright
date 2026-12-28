package cleanup

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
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

func TestArchiveIdlePanesFilteringDryRunAndSingleUndo(t *testing.T) {
	ctx := context.Background()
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
	msg, dryOut, err := ArchiveIdlePanes(ctx, st, nil, map[string]any{"window": "10m", "dryRun": true})
	if err != nil {
		t.Fatalf("dryRun: %v", err)
	}
	if !dryOut.DryRun || dryOut.ArchivedCount != 2 || !strings.Contains(msg, "Dry run") {
		t.Fatalf("dryRun outcome = %+v msg=%q", dryOut, msg)
	}

	// Real run archives only p-idle-1 and p-idle-2 atomically.
	_, out, err := ArchiveIdlePanes(ctx, st, nil, map[string]any{"window": "10m"})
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

func TestConsolidateTaskWhitespacePreservesParentsAndSingleUndo(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	mk := func(id, title, parentID string, order int) {
		t.Helper()
		props := map[string]any{"title": title, "order": order}
		if parentID != "" {
			props["parentId"] = parentID
		}
		if title == "" {
			props["spacer"] = true
		}
		if _, err := st.Create(ctx, "task", id, props); err != nil {
			t.Fatalf("create task %s: %v", id, err)
		}
	}

	mk("lead-1", "", "", 1)
	mk("lead-2", "", "", 2)
	mk("t-a", "Alpha", "", 3)
	mk("mid-1", "", "", 4)
	mk("mid-2", "", "", 5)
	mk("mid-3", "", "", 6)
	mk("t-b", "Beta", "", 7)
	mk("parent-blank", "", "", 8)
	mk("child-of-blank", "Kept child", "parent-blank", 1)
	mk("trail-1", "", "", 9)

	_, out, err := ConsolidateTaskWhitespace(ctx, st, map[string]any{})
	if err != nil {
		t.Fatalf("consolidate tasks: %v", err)
	}
	slices.Sort(out.ArchivedIDs)
	want := []string{"lead-1", "lead-2", "mid-2", "mid-3", "trail-1"}
	if !slices.Equal(out.ArchivedIDs, want) {
		t.Fatalf("archived = %v, want %v", out.ArchivedIDs, want)
	}

	// Spacer with child and single middle spacer MUST stay active.
	for _, kept := range []string{"mid-1", "parent-blank", "child-of-blank", "t-a", "t-b"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: kept})
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("task %s should remain active: rec=%+v err=%v", kept, rec, err)
		}
	}

	// Single undo restores all 5 archived spacers.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	for _, id := range want {
		rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("task %s should be restored after undo", id)
		}
	}
}

func TestConsolidateChecklistWhitespaceScopedAndUndo(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.Create(ctx, "checklist", "cl-1", map[string]any{"title": "List 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "checklist", "cl-2", map[string]any{"title": "List 2"}); err != nil {
		t.Fatal(err)
	}
	mkItem := func(id, clID, title string, order int) {
		t.Helper()
		if _, err := st.Create(ctx, "checklist_item", id, map[string]any{"checklistId": clID, "title": title, "order": order}); err != nil {
			t.Fatal(err)
		}
	}
	mkItem("i-lead", "cl-1", "", 1)
	mkItem("i-a", "cl-1", "One", 2)
	mkItem("i-b1", "cl-1", "", 3)
	mkItem("i-b2", "cl-1", "", 4)
	mkItem("i-c", "cl-1", "Two", 5)
	mkItem("other-blank", "cl-2", "", 1)

	_, out, err := ConsolidateChecklistWhitespace(ctx, st, map[string]any{"checklistId": "cl-1"})
	if err != nil {
		t.Fatalf("consolidate checklist: %v", err)
	}
	slices.Sort(out.ArchivedIDs)
	if !slices.Equal(out.ArchivedIDs, []string{"i-b2", "i-lead"}) {
		t.Fatalf("archived = %v, want [i-b2 i-lead]", out.ArchivedIDs)
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "other-blank"}); err != nil || rec.BoolProp("archived") {
		t.Fatalf("cl-2 item must stay untouched when scoped to cl-1")
	}
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "i-lead"}); err != nil || rec.BoolProp("archived") {
		t.Fatalf("i-lead should be restored after undo")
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

func TestArchiveIdlePanesClosesOnlyListedPanesNotInUse(t *testing.T) {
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
	_, out, err := ArchiveIdlePanes(ctx, st, m, map[string]any{"window": "10m"})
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
}

func TestConsolidateTaskWhitespaceFollowsTheOrderAndSectionsOfTheTasksPage(t *testing.T) {
	type row struct {
		id, title, parent, status string
		order                     int
	}
	doneBetween := []row{
		{id: "a", title: "A", order: 1}, {id: "s1", order: 2}, {id: "d", title: "D", status: "done", order: 3},
		{id: "s2", order: 4}, {id: "b", title: "B", order: 5},
	}
	for _, tc := range []struct {
		name string
		rows []row
		flat bool // ui.tasks_done_bottom is off
		want []string
	}{
		{name: "a task without an order comes last", rows: []row{
			{id: "a", title: "A", order: 1}, {id: "s", order: 2}, {id: "b", title: "B"},
		}},
		{name: "a done task between two spacers moves away", rows: doneBetween, want: []string{"s2"}},
		{name: "without a Done section it stays between them", rows: doneBetween, flat: true},
		{name: "a spacer right above the Done divider", rows: []row{
			{id: "a", title: "A", order: 1}, {id: "s", order: 2}, {id: "d", title: "D", status: "done", order: 3},
		}, want: []string{"s"}},
		{name: "a done task with open work below it is not in the Done section", rows: []row{
			{id: "a", title: "A", order: 1}, {id: "s", order: 2}, {id: "d", title: "D", status: "done", order: 3},
			{id: "k", title: "K", parent: "d", order: 1},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st := openTestStore(t)
			if tc.flat {
				if _, err := st.Upsert(ctx, "setting", "ui.tasks_done_bottom", map[string]any{"value": false}); err != nil {
					t.Fatal(err)
				}
			}
			for _, r := range tc.rows {
				props := map[string]any{"title": r.title, "spacer": r.title == "", "order": r.order, "parentId": r.parent, "status": cmp.Or(r.status, "todo")}
				if _, err := st.Create(ctx, "task", r.id, props); err != nil {
					t.Fatal(err)
				}
			}
			_, out, err := ConsolidateTaskWhitespace(ctx, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(out.ArchivedIDs, tc.want) {
				t.Fatalf("archived = %v, want %v", out.ArchivedIDs, tc.want)
			}
		})
	}
}
