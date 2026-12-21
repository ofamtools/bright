package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/store"
)

func newConfirmTestApp(t *testing.T) (*App, *store.Store, *mux.Multiplexer) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(func() { m.StopAll() })
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(140, 40)
	return a, st, m
}

func TestDeleteOpensConfirmDialogArchivesAndSupportsUndoAndRestore(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	tk, err := st.Create(ctx, "task", "task-confirm-1", map[string]any{
		"title":  "Important production task",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.Relate(ctx, tk.Ref(), "tagged", domain.Ref{Kind: "tag", ID: "tag-urgent"}, nil); err != nil {
		t.Fatalf("relate: %v", err)
	}

	// Switch to Tasks page and render once to populate cache.
	a.ui.page = pageTasks
	var out bytes.Buffer
	a.RenderFrame(&out)

	// 1. Pressing `d` opens confirmation dialog with Cancel focused by default (never deletes immediately).
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	if a.ui.overlay != overlayConfirm || a.ui.confirm == nil {
		t.Fatalf("expected overlayConfirm on `d`, got overlay=%q", a.ui.overlay)
	}
	if a.ui.confirm.selected != 0 {
		t.Fatalf("expected Cancel (0) selected by default, got %d", a.ui.confirm.selected)
	}

	// Render and verify human label & archive messaging are displayed.
	out.Reset()
	a.RenderFrame(&out)
	rendered := out.String()
	if !strings.Contains(rendered, "Confirm Archive") || !strings.Contains(rendered, "Important production task") {
		t.Fatalf("expected Confirm Archive dialog with human task title rendered")
	}

	// 2. Focus trap: pressing `]` or `d` inside confirm dialog must NOT switch page or archive.
	a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	if a.ui.page != pageTasks || a.ui.overlay != overlayConfirm {
		t.Fatalf("confirm dialog must trap focus and isolate bindings (page=%s overlay=%s)", a.ui.page, a.ui.overlay)
	}

	// 3. Pressing Enter immediately (on default Cancel) cancels safely!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected Enter on Cancel to close confirm dialog")
	}
	stillActive, err := st.Get(ctx, tk.Ref())
	if err != nil || stillActive.BoolProp("archived") {
		t.Fatalf("expected task still active after default Cancel, got %+v err=%v", stillActive, err)
	}

	// 4. Pressing `d` then `n` cancels safely!
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "n", Rune: 'n'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected `n` to close confirm dialog")
	}
	stillActive, _ = st.Get(ctx, tk.Ref())
	if stillActive.BoolProp("archived") {
		t.Fatalf("expected task still active after `n`")
	}

	// 5. Pressing `d` then `y` archives the task (preserving record & relations, hiding from active list).
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected `y` to close confirm dialog and archive")
	}
	archived, err := st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("archived task must remain in store, got err=%v", err)
	}
	if !archived.BoolProp("archived") {
		t.Fatalf("expected archived=true after `d` + `y`, got %+v", archived.Props)
	}
	rels, _ := st.Related(ctx, tk.Ref(), "tagged")
	if len(rels) != 1 {
		t.Fatalf("expected relations preserved after archive, got %d", len(rels))
	}
	a.refreshCacheIfNeeded()
	for _, row := range a.ui.cache.tasks {
		if row.ID == tk.ID {
			t.Fatalf("archived task should not appear in active tasks cache")
		}
	}

	// 6. Pressing `u` immediately unarchives the task!
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	a.refreshCacheIfNeeded()
	restored, _ := st.Get(ctx, tk.Ref())
	if restored.BoolProp("archived") {
		t.Fatalf("expected `u` undo to unarchive task")
	}

	// 7. Pressing `d` -> `l` (move to Confirm) -> `enter` archives via keyboard selection.
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	if a.ui.confirm == nil || a.ui.confirm.selected != 1 {
		t.Fatalf("expected `l` to focus Confirm button (1), got %+v", a.ui.confirm)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	archived, _ = st.Get(ctx, tk.Ref())
	if !archived.BoolProp("archived") {
		t.Fatalf("expected `d` + `l` + `enter` to archive task")
	}

	// 8. `record.restore` opens archived records picker and restores on Enter!
	a.executeBoundAction("record.restore", nil)
	if a.ui.overlay != overlayPicker || a.ui.picker == nil || len(a.ui.picker.items) != 1 {
		t.Fatalf("expected restore picker with 1 archived item, got overlay=%s picker=%+v", a.ui.overlay, a.ui.picker)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	restored, _ = st.Get(ctx, tk.Ref())
	if restored.BoolProp("archived") {
		t.Fatalf("expected restore picker selection to unarchive task")
	}
}

func TestConfirmDialogOptOutSetting(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	tk, err := st.Create(ctx, "task", "task-optout-1", map[string]any{
		"title":  "Opt-out test task",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.confirm_destructive"}, "value", false); err != nil {
		t.Fatalf("set setting: %v", err)
	}

	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// With ui.confirm_destructive=false, `d` archives directly without opening dialog.
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected no confirm dialog when ui.confirm_destructive=false, got %s", a.ui.overlay)
	}
	got, err := st.Get(ctx, tk.Ref())
	if err != nil || !got.BoolProp("archived") {
		t.Fatalf("expected task archived directly when confirm opt-out is false, got %+v err=%v", got, err)
	}
}

func TestShowArchivedSettingExposesArchivedTasks(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	tk, err := st.Create(ctx, "task", "task-vis-1", map[string]any{
		"title":  "Hidden until shown",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.Archive(ctx, tk.Ref()); err != nil {
		t.Fatalf("archive: %v", err)
	}

	a.refreshCacheIfNeeded()
	if len(a.ui.cache.tasks) != 0 {
		t.Fatalf("expected 0 active tasks by default, got %d", len(a.ui.cache.tasks))
	}

	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.show_archived"}, "value", true); err != nil {
		t.Fatalf("set ui.show_archived: %v", err)
	}
	a.refreshCacheIfNeeded()
	if len(a.ui.cache.tasks) != 1 || a.ui.cache.tasks[0].ID != tk.ID {
		t.Fatalf("expected archived task visible when ui.show_archived=true, got %+v", a.ui.cache.tasks)
	}
}

func TestDefaultHarnessDrivesFeedProfile(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"}, "value", "omp"); err != nil {
		t.Fatalf("set agent.default_harness: %v", err)
	}
	a.refreshCacheIfNeeded()

	prof := a.activeProfile()
	if prof.StringProp("harness") != "omp" {
		t.Fatalf("expected activeProfile harness=omp when agent.default_harness=omp, got %+v", prof)
	}
}
