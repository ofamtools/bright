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
	"ofam.dev/mabuchii/internal/page"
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

	// 6. Pressing `u` opens confirm dialog with undo preview; pressing `y` unarchives the task!
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm on `u`, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	a.refreshCacheIfNeeded()
	restored, _ := st.Get(ctx, tk.Ref())
	if restored.BoolProp("archived") {
		t.Fatalf("expected `u` + `y` undo to unarchive task")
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
	waitAway(t, a)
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

	// Pressing `u` + `y` once restores ALL 6 lanes!
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm on `u`, got %q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	for _, id := range []string{"lane-m-a", "lane-m-a-kid", "lane-m-b", "lane-m-c", "lane-m-d", "lane-m-e"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Errorf("merged lane %s should be restored by single u, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
}

func TestArchiveMergedKeyOnLanesAndFromPalette(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	// Seed 1 running lane + 3 fully-merged lane trees (4 merged lanes total).
	if _, err := st.Create(ctx, "lane", "lane-run-1", map[string]any{
		"title":      "Active Lane",
		"laneStatus": "running",
	}); err != nil {
		t.Fatalf("create running lane: %v", err)
	}
	for i, name := range []string{"Merged Root A", "Merged Root B", "Merged Root C"} {
		id := "lane-merged-" + string(rune('a'+i))
		if _, err := st.Create(ctx, "lane", id, map[string]any{
			"title":      name,
			"laneStatus": "merged",
		}); err != nil {
			t.Fatalf("create merged lane %s: %v", id, err)
		}
	}
	if _, err := st.Create(ctx, "lane", "lane-merged-a-sub", map[string]any{
		"title":      "Merged Child A1",
		"laneStatus": "merged",
		"parentId":   "lane-merged-a",
	}); err != nil {
		t.Fatalf("create merged child lane: %v", err)
	}
	a.reloadCache()

	// 1. Real keypress `A` on standalone Lanes page must open the bulk confirm modal and archive ALL 4 merged lanes.
	a.switchPage(pageLanes)
	var out bytes.Buffer
	a.RenderFrame(&out)
	if rec, ok := a.focusedRecord(); !ok || rec.Kind != "lane" {
		t.Fatalf("expected focused lane on pageLanes, got ok=%v kind=%q", ok, rec.Kind)
	}

	a.HandleKeyForTest(keymap.Key{Name: "A", Rune: 'A'})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("pressing A on pageLanes should open overlayConfirm, got overlay=%q status=%q", a.ui.overlay, a.ui.statusMsg)
	}
	out.Reset()
	a.RenderFrame(&out)
	if frame := out.String(); !strings.Contains(frame, "3 merged lane trees") || !strings.Contains(frame, "4 lanes total") {
		t.Fatalf("A on pageLanes should preview all 3 trees / 4 lanes, got:\n%s", frame)
	}
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	waitAway(t, a)
	for _, id := range []string{"lane-merged-a", "lane-merged-a-sub", "lane-merged-b", "lane-merged-c"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || !rec.BoolProp("archived") {
			t.Errorf("A on pageLanes should archive %s, got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}

	// Undo with `u` + `y` so all 4 merged lanes are active again for the Palette test.
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm on `u`, got %q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	a.reloadCache()

	// 2. Command Palette execution while focused on a SINGLE merged lane must NOT inject that lane's id:
	//    commandTarget must be empty, confirm must preview ALL 3 trees / 4 lanes, and confirming must archive ALL 4!
	sp, ok := a.catalog.Get("lane.archive_finished")
	if !ok {
		t.Fatalf("lane.archive_finished missing from catalog")
	}
	mergedRec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: "lane-merged-a"})
	if err != nil {
		t.Fatalf("get lane-merged-a: %v", err)
	}
	a.tell(pageLanes, page.Reveal{Record: mergedRec})
	out.Reset()
	a.RenderFrame(&out)
	if target, _ := a.commandTarget(sp); target.ID != "" {
		t.Fatalf("commandTarget(lane.archive_finished) must not lock onto single lane %q", target.ID)
	}
	a.paletteActionForTarget(sp, mergedRec, true)
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("paletteAction(lane.archive_finished) should open overlayConfirm, got overlay=%q status=%q", a.ui.overlay, a.ui.statusMsg)
	}
	out.Reset()
	a.RenderFrame(&out)
	if frame := out.String(); !strings.Contains(frame, "3 merged lane trees") || !strings.Contains(frame, "4 lanes total") {
		t.Fatalf("paletteAction should preview all 3 trees / 4 lanes (not 1!), got:\n%s", frame)
	}
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	waitAway(t, a)
	for _, id := range []string{"lane-merged-a", "lane-merged-a-sub", "lane-merged-b", "lane-merged-c"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id})
		if err != nil || !rec.BoolProp("archived") {
			t.Errorf("paletteAction should archive ALL merged lanes (%s missed), got archived=%v err=%v", id, rec.BoolProp("archived"), err)
		}
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: "lane-run-1"}); err != nil || rec.BoolProp("archived") {
		t.Errorf("running lane must remain active, got archived=%v err=%v", rec.BoolProp("archived"), err)
	}
}

func TestUndoClearConfirmsFromPaletteWithDestructivePromptsOff(t *testing.T) {
	a, st, _ := newConfirmTestApp(t)
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.confirm_destructive"}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	sp, ok := a.actionSpec("undo.clear")
	if !ok {
		t.Fatal("missing undo.clear")
	}
	a.paletteAction(sp)
	if dialog := confirmPage(a); dialog == nil || dialog.Choice() != 0 {
		t.Fatal("clear should offer cancellation by default")
	}
}

func TestPageConfirmationOnlyDispatchesOnAcceptance(t *testing.T) {
	a, _, _ := newConfirmTestApp(t)
	count := 0
	for _, key := range []keymap.Key{{Name: "esc"}, {Name: "enter"}, {Name: "y", Rune: 'y'}} {
		a.applyPageEffects(nil, func(any) { count++ }, []page.Effect{page.Confirm{Title: "Proceed?", Target: "Basket", ConfirmLabel: "Proceed", CancelLabel: "Cancel", Then: page.Result{Value: true}}})
		if c := confirmPage(a); c == nil || c.Confirming() || count != 0 {
			t.Fatalf("%s: expected Cancel focused before any dispatch", key.Name)
		}
		var out bytes.Buffer
		a.RenderFrame(&out)
		a.HandleKeyForTest(key)
		if confirmPage(a) != nil || (key.Name != "y" && count != 0) || (key.Name == "y" && count != 1) {
			t.Fatalf("%s: dispatch count %d", key.Name, count)
		}
	}
}

func TestUndoConfirmDialogPreviewsChangeAndRespectsCancelConfirmAndOptOut(t *testing.T) {
	ctx := store.ByUser(context.Background())
	a, st, _ := newConfirmTestApp(t)

	tk, err := st.Create(ctx, "task", "task-undo-preview-1", map[string]any{
		"title":  "Ship undo confirmation",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.SetProperty(ctx, tk.Ref(), "status", "in_progress"); err != nil {
		t.Fatalf("update status: %v", err)
	}

	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// 1. Pressing `u` opens overlayConfirm showing change summary, record, and user origin.
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	c := confirmPage(a)
	if a.ui.overlay != overlayConfirm || c == nil {
		t.Fatalf("expected overlayConfirm on `u`, got overlay=%q", a.ui.overlay)
	}
	if c.Choice() != 0 {
		t.Fatalf("expected Cancel (0) focused by default, got %d", c.Choice())
	}
	var out bytes.Buffer
	a.RenderFrame(&out)
	frame := screenText(a)
	for _, want := range []string{"Confirm Undo", "Updated status", "task:Ship undo confirmation", "origin: user"} {
		if !strings.Contains(frame, want) {
			t.Errorf("undo confirm dialog missing %q\n%s", want, frame)
		}
	}

	// 2. Pressing `n` cancels without undoing.
	a.HandleKeyForTest(keymap.Key{Name: "n", Rune: 'n'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected `n` to close confirm dialog, got %q", a.ui.overlay)
	}
	still, err := st.Get(ctx, tk.Ref())
	if err != nil || still.StringProp("status") != "in_progress" {
		t.Fatalf("expected edit preserved after cancel `n`, got status=%q err=%v", still.StringProp("status"), err)
	}

	// 3. Pressing `u` then `esc` also cancels without undoing.
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected `esc` to close confirm dialog, got %q", a.ui.overlay)
	}
	still, _ = st.Get(ctx, tk.Ref())
	if still.StringProp("status") != "in_progress" {
		t.Fatalf("expected edit preserved after `esc`, got status=%q", still.StringProp("status"))
	}

	// 4. Pressing `u` then `y` executes the undo.
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected `y` to close confirm dialog, got %q", a.ui.overlay)
	}
	reverted, _ := st.Get(ctx, tk.Ref())
	if reverted.StringProp("status") != "todo" {
		t.Fatalf("expected status reverted to todo after `u` + `y`, got %q", reverted.StringProp("status"))
	}

	// 5. Pipeline-originated change -> record.undo_other previews origin: pipeline and reverts on confirm.
	pipeCtx := domain.WithOrigin(context.Background(), "pipeline")
	if _, err := st.SetProperty(pipeCtx, tk.Ref(), "priority", "p0"); err != nil {
		t.Fatalf("pipeline update: %v", err)
	}
	a.executeBoundAction("record.undo_other", nil)
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm for record.undo_other, got %q", a.ui.overlay)
	}
	out.Reset()
	a.RenderFrame(&out)
	otherFrame := screenText(a)
	for _, want := range []string{"Confirm Undo Other", "task:Ship undo confirmation", "origin: pipeline"} {
		if !strings.Contains(otherFrame, want) {
			t.Errorf("undo_other confirm dialog missing %q\n%s", want, otherFrame)
		}
	}
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	reverted, _ = st.Get(ctx, tk.Ref())
	if reverted.StringProp("priority") == "p0" {
		t.Fatalf("expected pipeline priority change reverted on confirm, still %q", reverted.StringProp("priority"))
	}

	// 6. record.undo_node and record.undo_goto open overlayConfirm with node/walk preview.
	tree, err := st.UndoTree(ctx, 50)
	if err != nil || tree.CurrentID == "" {
		t.Fatalf("expected non-empty undo tree, got err=%v current=%q", err, tree.CurrentID)
	}
	a.confirmOrRunAction("record.undo_node", map[string]any{"nodeId": tree.CurrentID})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm for record.undo_node, got %q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	a.confirmOrRunAction("record.undo_goto", map[string]any{"nodeId": "root"})
	if a.ui.overlay != overlayConfirm {
		t.Fatalf("expected overlayConfirm for record.undo_goto, got %q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 7. With ui.confirm_destructive=false, `u` executes immediately without opening overlayConfirm.
	if _, err := st.SetProperty(ctx, tk.Ref(), "status", "done"); err != nil {
		t.Fatalf("update status to done: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.confirm_destructive"}, "value", false); err != nil {
		t.Fatalf("disable confirm_destructive: %v", err)
	}
	// Make sure the latest user edit is the task change (setting update above is also a user edit).
	if _, err := st.SetProperty(ctx, tk.Ref(), "status", "blocked"); err != nil {
		t.Fatalf("update status to blocked: %v", err)
	}
	a.refreshCacheIfNeeded()

	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected no confirm dialog when ui.confirm_destructive=false, got %q", a.ui.overlay)
	}
	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("status") != "done" {
		t.Fatalf("expected immediate undo to status=done when confirm_destructive=false, got %q", got.StringProp("status"))
	}
}

func TestUndoConfirmSkipsDialogWhenNothingUndoable(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// Fresh store: no undoable mutations -> pressing `u` must NOT open overlayConfirm.
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected no confirm dialog when nothing to undo, got %q", a.ui.overlay)
	}
	if !strings.Contains(strings.ToLower(a.ui.statusMsg), "nothing to undo") {
		t.Fatalf("expected 'nothing to undo' status message, got %q", a.ui.statusMsg)
	}

	// Only a non-user mutation exists -> `u` (record.undo) must skip confirm dialog and show guidance.
	pipeCtx := domain.WithOrigin(ctx, "pipeline")
	if _, err := st.Create(pipeCtx, "task", "task-pipe-only", map[string]any{"title": "Pipeline task"}); err != nil {
		t.Fatalf("create pipeline task: %v", err)
	}
	a.HandleKeyForTest(keymap.Key{Name: "u", Rune: 'u'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected no confirm dialog when only non-user changes exist, got %q", a.ui.overlay)
	}
	if !strings.Contains(a.ui.statusMsg, "record.undo_other") {
		t.Fatalf("expected status guidance mentioning record.undo_other, got %q", a.ui.statusMsg)
	}
}

func TestDestructiveCatalogActionsOpenConfirmDialog(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newConfirmTestApp(t)

	expectedDestructive := []string{
		"record.undo", "record.undo_other", "record.undo_goto", "record.undo_node", "relation.remove",
		"ui.dashboard.cancel",
		"service.stop", "web.share_stop", "queue.close",
		"setting.reset", "setting.reset_all", "setting.reset_default",
		"binding.unbind", "binding.reset", "binding.reset_default",
		"view.reset", "view.remove_slot", "noun.remove_field", "pipeline.remove_step",
		"pane.archive_done", "pane.archive_ended", "task.archive_untitled",
		"document.archive_missing", "link.archive_broken", "message.drop", "register.clear",
	}
	for _, id := range expectedDestructive {
		sp, ok := a.catalog.Get(id)
		if !ok {
			t.Errorf("catalog missing action %q", id)
			continue
		}
		if !sp.Destructive {
			t.Errorf("action %q should have Destructive=true", id)
		}
	}

	expectedNonDestructive := []string{
		"dot.clear", "record.clear_marks", "feed.filter_reset",
		"page.close_tab", "ui.tabs.close", "ui.change.steps_close",
	}
	for _, id := range expectedNonDestructive {
		if sp, ok := a.catalog.Get(id); ok && sp.Destructive {
			t.Errorf("pure UI action %q must remain non-destructive", id)
		}
	}

	if _, err := st.Create(ctx, "queue_entry", "qe-confirm-1", map[string]any{"title": "Test entry", "status": "waiting"}); err != nil {
		t.Fatalf("create queue_entry: %v", err)
	}
	a.refreshCacheIfNeeded()

	cases := []struct {
		action string
		args   map[string]any
	}{
		{"ui.dashboard.cancel", nil},
		{"setting.reset_all", nil},
		{"binding.unbind", map[string]any{"id": "bind.page.g4"}},
		{"queue.close", map[string]any{"id": "qe-confirm-1"}},
	}
	for _, tc := range cases {
		a.confirmOrRunAction(tc.action, tc.args)
		if a.ui.overlay != overlayConfirm {
			t.Fatalf("%s: expected overlayConfirm with ui.confirm_destructive=true, got %q", tc.action, a.ui.overlay)
		}
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		if a.ui.overlay != overlayNone {
			t.Fatalf("%s: expected esc to close confirm dialog, got %q", tc.action, a.ui.overlay)
		}
	}
}
