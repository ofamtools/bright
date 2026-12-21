package dispatch

import (
	"context"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/store"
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
