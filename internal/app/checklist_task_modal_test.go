package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func TestQuickTaskModalOperatesOnChecklistsAndChecklistItems(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 32, "Default list task")

	// Verify opt-out setting is seeded with valid 10-group category and default true.
	setRec, err := a.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_modal_checklist_mode"})
	if err != nil || !setRec.BoolProp("value") {
		t.Fatalf("setting ui.tasks_modal_checklist_mode = %+v (err=%v), want true", setRec, err)
	}
	if cat := setRec.StringProp("category"); domain.SettingCategoryOrder(cat) == len(domain.SettingCategories) {
		t.Fatalf("setting category %q is not in the 10 valid groups", cat)
	}

	// Seed a custom checklist with checklist_item records directly in Store.
	if _, err := a.store.Create(ctx, "checklist", "cl-ship", map[string]any{
		"title":  "Ship Checklist",
		"states": []string{"todo", "doing", "done"},
		"order":  1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.Create(ctx, "checklist_item", "ci-tag", map[string]any{
		"title":       "Tag release",
		"checklistId": "cl-ship",
		"state":       "todo",
		"level":       1,
		"order":       10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.Create(ctx, "checklist_item", "ci-notes", map[string]any{
		"title":       "Write notes",
		"checklistId": "cl-ship",
		"state":       "todo",
		"level":       1,
		"order":       20,
	}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()

	// 1. Open quick task modal with T: defaults to Tasks list with Lists sidebar visible.
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	if !a.ui.tasksModalOpen() {
		t.Fatalf("expected T to open tasks modal, got overlay=%q", a.ui.currentOverlay())
	}
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	scr := screenText(a)
	if !strings.Contains(scr, "LISTS") || !strings.Contains(scr, "Ship") || !strings.Contains(scr, "Default list task") {
		t.Fatalf("expected Lists sidebar and default list task:\n%s", scr)
	}

	// 2. Switch to Ship Checklist via h -> j -> enter.
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	f, ok := a.modalFacts(overlayTasks)
	if !ok || f.Extra["checklistId"] != "cl-ship" || f.Focused.Kind != "checklist_item" || f.Focused.ID != "ci-tag" {
		t.Fatalf("expected Ship Checklist ci-tag focused, got ok=%v focused=%+v extra=%+v", ok, f.Focused, f.Extra)
	}

	// 3. Toggle/cycle checklist_item state with space (todo -> doing -> done).
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	it, err := a.store.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "ci-tag"})
	if err != nil || it.StringProp("state") != "done" {
		t.Fatalf("expected ci-tag state=done after 2x space, got %q (err=%v)", it.StringProp("state"), err)
	}

	// 4. Add a new checklist_item with o, type title, and commit with esc.
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	typeKeysForTest(a, "Verify checksums")
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	items, err := a.store.List(ctx, domain.Query{Kind: "checklist_item", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	foundNew := false
	for _, rec := range items {
		if rec.Title() == "Verify checksums" && rec.StringProp("checklistId") == "cl-ship" && rec.StringProp("state") == "todo" {
			foundNew = true
			break
		}
	}
	if !foundNew {
		t.Fatalf("expected newly created checklist_item 'Verify checksums' in cl-ship, got %+v", items)
	}

	// 5. Render frame on Ship Checklist and confirm human titles without raw IDs.
	sink.Reset()
	a.RenderFrame(&sink)
	scrShip := screenText(a)
	if !strings.Contains(scrShip, "Ship Checklist") || !strings.Contains(scrShip, "Verify checksums") || strings.Contains(scrShip, "cl-ship") {
		t.Fatalf("unexpected rendered Ship Checklist modal frame:\n%s", scrShip)
	}

	// 6. Create a new checklist from the modal sidebar via h -> o -> type name -> enter.
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	typeKeysForTest(a, "Groceries")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.refreshCacheIfNeeded()
	lists, err := a.store.List(ctx, domain.Query{Kind: "checklist", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	foundGroceries := false
	for _, cl := range lists {
		if cl.Title() == "Groceries" {
			foundGroceries = true
			break
		}
	}
	if !foundGroceries {
		t.Fatalf("expected checklist 'Groceries' created from modal sidebar, got %+v", lists)
	}

	// 7. Opt-out ui.tasks_modal_checklist_mode=false restores flat all-tasks modal.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if _, err := a.store.Create(ctx, "task", "t-other-list", map[string]any{
		"title":       "Task in Ship",
		"checklistId": "cl-ship",
		"status":      "todo",
		"level":       1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_modal_checklist_mode"}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	sink.Reset()
	a.RenderFrame(&sink)
	scrOff := screenText(a)
	if strings.Contains(scrOff, "LISTS") || !strings.Contains(scrOff, "Default list task") || !strings.Contains(scrOff, "Task in Ship") {
		t.Fatalf("opt-out should show flat all-tasks modal without Lists sidebar:\n%s", scrOff)
	}
}

func TestTasksModalSidebarBindingsAndReopenChecklistItems(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 120, 32, "Default task")
	if _, err := a.store.Create(ctx, "checklist", "cl-ops", map[string]any{
		"title":  "Ops Checklist",
		"states": []string{"open", "done"},
		"order":  1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.Create(ctx, "checklist_item", "ci-ops-1", map[string]any{
		"title":       "Check alerts",
		"checklistId": "cl-ops",
		"state":       "open",
		"level":       1,
		"order":       10,
	}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()

	// Open quick task modal (T), focus Lists sidebar (h), move to Ops Checklist (j).
	a.HandleKeyForTest(keymap.Key{Name: "T", Rune: 'T'})
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})

	// Pin via `p` in modal Lists sidebar.
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	a.refreshCacheIfNeeded()
	cl, err := a.store.Get(ctx, domain.Ref{Kind: "checklist", ID: "cl-ops"})
	if err != nil || !cl.BoolProp("pinned") {
		t.Fatalf("expected p in modal sidebar to pin cl-ops, got pinned=%v err=%v", cl.BoolProp("pinned"), err)
	}

	// Rename via `r` in modal Lists sidebar.
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	typeKeysForTest(a, "Ops Runbook")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.refreshCacheIfNeeded()
	cl, err = a.store.Get(ctx, domain.Ref{Kind: "checklist", ID: "cl-ops"})
	if err != nil || cl.Title() != "Ops Runbook" {
		t.Fatalf("expected r in modal sidebar to rename cl-ops, got %q (err=%v)", cl.Title(), err)
	}

	// Edit states via `S` in modal Lists sidebar.
	a.HandleKeyForTest(keymap.Key{Name: "S", Rune: 'S'})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	typeKeysForTest(a, "open, verified, shipped")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.refreshCacheIfNeeded()
	cl, err = a.store.Get(ctx, domain.Ref{Kind: "checklist", ID: "cl-ops"})
	if err != nil {
		t.Fatal(err)
	}
	states := domain.ListStateNames(domain.ParseListStates(cl.Props["states"]))
	if len(states) != 3 || states[2] != "shipped" {
		t.Fatalf("expected S in modal sidebar to persist custom states, got %v", states)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// Reopening cl-ops via checklist.new_modal --id must recognize existing checklist_item
	// records and NOT create a spurious blank task or enter insert mode.
	beforeTasks, err := a.store.List(ctx, domain.Query{Kind: "task", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	a.executeBoundAction("checklist.new_modal", map[string]any{"id": "cl-ops"})
	if !a.ui.tasksModalOpen() || a.ui.isOverlayInsert() {
		t.Fatalf("expected checklist.new_modal on checklist_item list to open in normal mode, got overlay=%q insert=%v", a.ui.currentOverlay(), a.ui.isOverlayInsert())
	}
	afterTasks, err := a.store.List(ctx, domain.Query{Kind: "task", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(afterTasks) != len(beforeTasks) {
		t.Fatalf("checklist.new_modal created spurious task(s): before=%d after=%d", len(beforeTasks), len(afterTasks))
	}
	f, ok := a.modalFacts(overlayTasks)
	if !ok || f.Extra["checklistId"] != "cl-ops" || f.Focused.Kind != "checklist_item" || f.Focused.ID != "ci-ops-1" {
		t.Fatalf("expected cl-ops ci-ops-1 focused, got ok=%v focused=%+v extra=%+v", ok, f.Focused, f.Extra)
	}
}
