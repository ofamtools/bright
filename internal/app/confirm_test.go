package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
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
	c := confirmPage(a)
	if a.ui.overlay != overlayConfirm || c == nil {
		t.Fatalf("expected overlayConfirm on `d`, got overlay=%q", a.ui.overlay)
	}
	if c.Choice() != 0 {
		t.Fatalf("expected Cancel (0) selected by default, got %d", c.Choice())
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
	if c := confirmPage(a); c == nil || c.Choice() != 1 {
		t.Fatalf("expected `l` to focus Confirm button (1), got %+v", c)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	archived, _ = st.Get(ctx, tk.Ref())
	if !archived.BoolProp("archived") {
		t.Fatalf("expected `d` + `l` + `enter` to archive task")
	}

	// 8. `record.restore` opens archived records picker and restores on Enter!
	a.executeBoundAction("record.restore", nil)
	if a.ui.overlay != overlayPicker || !a.dialogOpen() || len(pickerItems(a)) != 1 {
		t.Fatalf("expected restore picker with 1 archived item, got overlay=%s picker=%+v", a.ui.overlay, pickerItems(a))
	}
	pickFocused(a)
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

func TestLaneArchiveFinishedConfirmSkipsWhenZeroReadyAndShowsHumanPreview(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	// Only a done-only tree and a running lane exist -> 0 archivable trees!
	runningLane, err := st.Create(ctx, "lane", "lane-run-xyz", map[string]any{
		"title":      "Active Refactor",
		"laneStatus": "running",
	})
	if err != nil {
		t.Fatalf("create running lane: %v", err)
	}
	if _, err := st.Create(ctx, "lane", "lane-done-xyz", map[string]any{
		"title":      "Done Unmerged Work",
		"laneStatus": "done",
	}); err != nil {
		t.Fatalf("create done lane: %v", err)
	}
	a.reloadCache()

	// Invoking lane.archive_finished while focused on the running lane must NOT auto-inject
	// runningLane.ID and must skip the confirm modal with a clear status message.
	a.executeActionForTarget("lane.archive_finished", nil, runningLane, true)
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected no confirm dialog when 0 trees are merged-ready, got overlay=%q", a.ui.overlay)
	}
	if !strings.Contains(a.ui.statusMsg, "No fully merged lane trees to archive (1 done tree still unmerged)") {
		t.Fatalf("unexpected zero-ready statusMsg: %q", a.ui.statusMsg)
	}

	// Now add 5 fully merged trees (6 lanes total) to verify up-to-4 titles + (+1 more) & ZERO raw IDs.
	for i, name := range []string{"Alpha Feature", "Beta Fix", "Gamma Cleanup", "Delta Polish", "Epsilon Extra"} {
		id := "lane-m-" + string(rune('a'+i))
		if _, err := st.Create(ctx, "lane", id, map[string]any{
			"title":      name,
			"laneStatus": "merged",
		}); err != nil {
			t.Fatalf("create merged lane %s: %v", id, err)
		}
	}
	if _, err := st.Create(ctx, "lane", "lane-m-a-kid", map[string]any{
		"title":      "Alpha Sublane",
		"laneStatus": "merged",
		"parentId":   "lane-m-a",
	}); err != nil {
		t.Fatalf("create merged sublane: %v", err)
	}
	a.reloadCache()

	// Trigger while focused on the running lane -> opens confirm preview of ALL 5 merged trees (6 lanes).
	a.executeActionForTarget("lane.archive_finished", nil, runningLane, true)
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm when merged trees exist, got %q", a.ui.overlay)
	}
	var out bytes.Buffer
	a.RenderFrame(&out)
	frame := out.String()
	for _, want := range []string{"Archive Merged Lane Trees", "5 merged lane trees", "6 lanes total", "Alpha Feature", "Delta Polish", "+1 more"} {
		if !strings.Contains(frame, want) {
			t.Errorf("confirm modal missing %q", want)
		}
	}
	if strings.Contains(frame, "lane-m-a") || strings.Contains(frame, "lane-run-xyz") {
		t.Errorf("confirm modal must never leak raw lane IDs")
	}

	// Confirm with `y` -> archives all 6 merged lanes in one batch while keeping running & done lanes active!
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected confirm modal closed after y, got %q", a.ui.overlay)
	}
	for _, id := range []string{"lane-m-a", "lane-m-a-kid", "lane-m-b", "lane-m-c", "lane-m-d", "lane-m-e"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || !rec.BoolProp("archived") {
			t.Errorf("merged lane %s should be archived, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
	for _, id := range []string{"lane-run-xyz", "lane-done-xyz"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Errorf("unmerged lane %s must remain active, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}

	// Pressing `u` once restores ALL 6 lanes!
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	for _, id := range []string{"lane-m-a", "lane-m-a-kid", "lane-m-b", "lane-m-c", "lane-m-d", "lane-m-e"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Errorf("merged lane %s should be restored by single u, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
}
