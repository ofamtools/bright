package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestRecordDeleteArchivesByDefaultAndRestores(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)
	disp.SetOwner(func() bool { return true })

	created, err := disp.Execute(ctx, "task.create", map[string]any{"title": "Keep in archive"})
	if err != nil {
		t.Fatalf("task.create: %v", err)
	}
	tk := created.Data.(domain.Record)

	// Default record.delete MUST archive (not permanently delete).
	delRes, err := disp.Execute(ctx, "record.delete", map[string]any{"kind": "task", "id": tk.ID})
	if err != nil {
		t.Fatalf("record.delete: %v", err)
	}
	if !strings.Contains(strings.ToLower(delRes.Message), "archived") {
		t.Fatalf("expected archive message, got %q", delRes.Message)
	}

	// Record still exists in store with archived=true.
	got, err := st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("expected archived task still in store: %v", err)
	}
	if !got.BoolProp("archived") {
		t.Fatalf("expected archived=true, got %+v", got.Props)
	}

	// Default record.list hides archived; includeArchived=true shows it.
	listActive, err := disp.Execute(ctx, "record.list", map[string]any{"kind": "task"})
	if err != nil {
		t.Fatalf("record.list active: %v", err)
	}
	for _, r := range listActive.Data.([]domain.Record) {
		if r.ID == tk.ID {
			t.Fatalf("archived task should not be returned by default record.list")
		}
	}
	listAll, err := disp.Execute(ctx, "record.list", map[string]any{"kind": "task", "includeArchived": true})
	if err != nil {
		t.Fatalf("record.list includeArchived: %v", err)
	}
	found := false
	for _, r := range listAll.Data.([]domain.Record) {
		if r.ID == tk.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("archived task should be returned when includeArchived=true")
	}

	// record.restore unarchives the record.
	if _, err := disp.Execute(ctx, "record.restore", map[string]any{"kind": "task", "id": tk.ID}); err != nil {
		t.Fatalf("record.restore: %v", err)
	}
	got, err = st.Get(ctx, tk.Ref())
	if err != nil || got.BoolProp("archived") {
		t.Fatalf("expected task restored, got %+v err=%v", got, err)
	}

	// Explicit permanent=true removes the record from SQLite (still undoable via record.undo).
	if _, err := disp.Execute(ctx, "record.delete", map[string]any{"kind": "task", "id": tk.ID, "permanent": true}); err != nil {
		t.Fatalf("record.delete permanent: %v", err)
	}
	if _, err := st.Get(ctx, tk.Ref()); err == nil {
		t.Fatalf("expected permanent delete to remove record from records table")
	}
	if _, err := disp.Execute(ctx, "record.undo", nil); err != nil {
		t.Fatalf("record.undo: %v", err)
	}
	if _, err := st.Get(ctx, tk.Ref()); err != nil {
		t.Fatalf("expected record.undo to restore permanently deleted record: %v", err)
	}
}

func TestDefaultHarnessSettingAppliesEverywhere(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"}, "value", "omp"); err != nil {
		t.Fatalf("set agent.default_harness: %v", err)
	}

	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)
	disp.SetOwner(func() bool { return true })

	taskRes, err := disp.Execute(ctx, "task.create", map[string]any{"title": "OMP default task"})
	if err != nil {
		t.Fatalf("task.create: %v", err)
	}
	if got := taskRes.Data.(domain.Record).StringProp("harness"); got != "omp" {
		t.Fatalf("expected task.create harness=omp, got %q", got)
	}

	paneRes, err := disp.Execute(ctx, "pane.spawn", map[string]any{"title": "OMP default pane"})
	if err != nil {
		t.Fatalf("pane.spawn: %v", err)
	}
	if got := paneRes.Data.(domain.Record).StringProp("harness"); got != "omp" {
		t.Fatalf("expected pane.spawn harness=omp, got %q", got)
	}

	turnRes, err := disp.Execute(ctx, "turn.create", map[string]any{"prompt": "hello omp"})
	if err != nil {
		t.Fatalf("turn.create: %v", err)
	}
	if got := turnRes.Data.(domain.Record).StringProp("harness"); got != "omp" {
		t.Fatalf("expected turn.create harness=omp, got %q", got)
	}
}

func TestRecordDeleteLaneArchivesSubtreeBottomUpAndUndoesAsOne(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cat := catalog.NewDefault()
	disp := New(st, cat, nil, nil)
	disp.SetOwner(func() bool { return true })

	root, _ := st.Create(ctx, "lane", "lane-root", map[string]any{"title": "Root Lane", "laneStatus": "done"})
	mid, _ := st.Create(ctx, "lane", "lane-mid", map[string]any{"title": "Mid Lane", "parentId": root.ID, "laneStatus": "done"})
	leaf1, _ := st.Create(ctx, "lane", "lane-leaf1", map[string]any{"title": "Leaf 1", "parentId": mid.ID, "laneStatus": "done"})
	leaf2, _ := st.Create(ctx, "lane", "lane-leaf2", map[string]any{"title": "Leaf 2", "parentId": mid.ID, "laneStatus": "done"})
	other, _ := st.Create(ctx, "lane", "lane-other", map[string]any{"title": "Other Root", "laneStatus": "running"})

	res, err := disp.Execute(ctx, "record.delete", map[string]any{"kind": "lane", "id": root.ID})
	if err != nil {
		t.Fatalf("record.delete root lane: %v", err)
	}
	if !strings.Contains(res.Message, "3 sublane") {
		t.Fatalf("expected subtree archive summary, got %q", res.Message)
	}

	// All 4 lanes in the tree must be archived; unrelated lane stays active (zero orphans!).
	for _, id := range []string{root.ID, mid.ID, leaf1.ID, leaf2.ID} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || !rec.BoolProp("archived") {
			t.Fatalf("expected %s archived, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
	if rec, err := st.Get(ctx, other.Ref()); err != nil || rec.BoolProp("archived") {
		t.Fatalf("unrelated lane must stay active, got archived=%v err=%v", rec.BoolProp("archived"), err)
	}

	// Verify event order was bottom-up: leaf1, leaf2 -> mid -> root (newest event is root).
	events, err := st.Events(ctx, 20)
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	var updatedIDs []string
	for _, ev := range events {
		if ev.Kind == "record.updated" {
			updatedIDs = append(updatedIDs, ev.Ref.ID)
		}
	}
	if len(updatedIDs) < 4 || updatedIDs[0] != root.ID || updatedIDs[1] != mid.ID {
		t.Fatalf("expected newest archive events [root mid leaf...], got %v", updatedIDs)
	}

	// One single record.undo restores the entire 4-lane tree!
	if _, err := disp.Execute(ctx, "record.undo", nil); err != nil {
		t.Fatalf("record.undo: %v", err)
	}
	for _, id := range []string{root.ID, mid.ID, leaf1.ID, leaf2.ID} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("expected %s restored after single undo, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
}
