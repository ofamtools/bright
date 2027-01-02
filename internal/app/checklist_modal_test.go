package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func typeKeysForTest(a *App, s string) {
	for _, r := range s {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
}

func disableUnifiedChecklistsForLegacyTest(t *testing.T, a *App) {
	t.Helper()
	if err := a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.tasks_unified_checklists", "key": "value", "value": false}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
}

func pressChecklistModalKey(a *App) {
	a.HandleKeyForTest(keymap.Key{Name: "t", Rune: 't'})
	a.HandleKeyForTest(keymap.Key{Name: "c", Rune: 'c'})
}

func TestUnifiedChecklistNewModalCreatesTaskScopedToList(t *testing.T) {
	a := newInvariantsTestApp(t)
	pressChecklistModalKey(a)
	if !a.ui.tasksModalOpen() || !a.ui.isOverlayInsert() {
		t.Fatalf("t c with unified checklists should open tasks modal in insert mode, got overlay=%q insert=%v", a.ui.currentOverlay(), a.ui.isOverlayInsert())
	}
	f, ok := a.modalFacts(overlayTasks)
	if !ok || !f.Editing || f.Focused.Kind != "task" || f.Extra["checklistId"] == "" {
		t.Fatalf("expected editing task in unified checklist modal, got ok=%v editing=%v kind=%q extra=%v", ok, f.Editing, f.Focused.Kind, f.Extra)
	}
	cid := f.Extra["checklistId"]
	typeKeysForTest(a, "Ship unified list modal")
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.ui.tasksModalOpen() || a.ui.isOverlayInsert() {
		t.Fatalf("first esc should leave insert mode inside unified modal, got overlay=%q insert=%v", a.ui.currentOverlay(), a.ui.isOverlayInsert())
	}
	rec, err := a.store.Get(context.Background(), f.Focused.Ref())
	if err != nil || rec.Title() != "Ship unified list modal" || rec.StringProp("checklistId") != cid {
		t.Fatalf("expected saved task scoped to %s, got rec=%+v err=%v", cid, rec, err)
	}
	pressChecklistModalKey(a)
	if a.ui.tasksModalOpen() {
		t.Fatalf("t c should close unified checklist modal, got overlay=%q", a.ui.currentOverlay())
	}
}

func TestChecklistNewModalCreatesAndStartsTyping(t *testing.T) {
	a := newInvariantsTestApp(t)
	disableUnifiedChecklistsForLegacyTest(t, a)
	pressChecklistModalKey(a)
	if !a.ui.checklistModalOpen() || !a.ui.isOverlayInsert() {
		t.Fatalf("t c should open checklist modal in insert mode, got overlay=%q insert=%v", a.ui.currentOverlay(), a.ui.isOverlayInsert())
	}
	f, ok := a.modalFacts(overlayChecklist)
	if !ok || !f.Editing || f.Focused.Kind != "checklist_item" {
		t.Fatalf("expected editing checklist_item in modal, got ok=%v editing=%v kind=%q", ok, f.Editing, f.Focused.Kind)
	}
	typeKeysForTest(a, "Ship checklist modal")
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.ui.checklistModalOpen() || a.ui.isOverlayInsert() {
		t.Fatalf("first esc should leave insert mode inside modal, got overlay=%q insert=%v", a.ui.currentOverlay(), a.ui.isOverlayInsert())
	}
	rec, err := a.store.Get(context.Background(), f.Focused.Ref())
	if err != nil || rec.Title() != "Ship checklist modal" {
		t.Fatalf("expected saved item text, got rec=%+v err=%v", rec, err)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.checklistModalOpen() {
		t.Fatalf("second esc should close checklist modal, got overlay=%q", a.ui.currentOverlay())
	}
	pressChecklistModalKey(a)
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	pressChecklistModalKey(a)
	if a.ui.checklistModalOpen() {
		t.Fatalf("t c should close the checklist modal too, got overlay=%q", a.ui.currentOverlay())
	}
}

func TestChecklistModalAutoInsertOptOutAndReopenByID(t *testing.T) {
	a := newInvariantsTestApp(t)
	disableUnifiedChecklistsForLegacyTest(t, a)
	if err := a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.checklist_modal_auto_insert", "key": "value", "value": false}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.executeBoundAction("checklist.new_modal", map[string]any{"title": "Standup"})
	if !a.ui.checklistModalOpen() || a.ui.isOverlayInsert() {
		t.Fatalf("expected modal in normal mode when auto_insert=false, got overlay=%q insert=%v", a.ui.currentOverlay(), a.ui.isOverlayInsert())
	}
	f, _ := a.modalFacts(overlayChecklist)
	cid := f.Extra["checklistId"]
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	a.executeBoundAction("checklist.new_modal", map[string]any{"id": cid})
	if !a.ui.checklistModalOpen() {
		t.Fatalf("expected reopening checklist by id to open modal")
	}
	if f2, _ := a.modalFacts(overlayChecklist); f2.Extra["checklistId"] != cid {
		t.Fatalf("reopened checklistId = %q, want %q", f2.Extra["checklistId"], cid)
	}
}

func TestInlineSlashCommandsInChecklistAndTaskModals(t *testing.T) {
	a := newInvariantsTestApp(t)
	disableUnifiedChecklistsForLegacyTest(t, a)
	pressChecklistModalKey(a)
	typeKeysForTest(a, "Milk /state")
	if !a.prefixes.isActive() {
		t.Fatalf("expected / prefix popup active in checklist_modal")
	}
	item, ok := a.prefixes.selected()
	if !ok || item.runAction == nil || item.badge != "state" {
		t.Fatalf("expected state picker slash command selected, got %+v ok=%v", item, ok)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.currentOverlay() != overlayPicker {
		t.Fatalf("expected /state to open state picker over checklist modal, got overlay=%q", a.ui.currentOverlay())
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if !a.ui.checklistModalOpen() {
		t.Fatalf("expected closing state picker to return to checklist modal, got overlay=%q", a.ui.currentOverlay())
	}
	f, _ := a.modalFacts(overlayChecklist)
	if got := strings.TrimSpace(f.Focused.Title()); got != "Milk" {
		t.Fatalf("expected stripped+committed item title %q, got %q", "Milk", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	a.openTasksModal()
	a.HandleKeyForTest(keymap.Key{Name: "A"})
	typeKeysForTest(a, " /priority")
	if !a.prefixes.isActive() {
		t.Fatalf("expected / prefix popup active in tasks_modal")
	}
	if sel, ok := a.prefixes.selected(); !ok || sel.runAction == nil || sel.label != "/priority" {
		t.Fatalf("expected /priority slash command selected, got %+v ok=%v", sel, ok)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.currentOverlay() != overlayPicker {
		t.Fatalf("expected /priority to open priority picker over tasks modal, got overlay=%q", a.ui.currentOverlay())
	}
	if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "task", ID: "task-a"}); err != nil || strings.Contains(rec.Title(), "/priority") {
		t.Fatalf("expected /priority stripped from task title, got rec=%+v err=%v", rec, err)
	}
}

// The filters of the page below are not those of the modal: it shows its own checklist, opens it
// at its first row, and makes no item in a list that has some.
func TestChecklistModalIgnoresTheFiltersOfThePageBelow(t *testing.T) {
	for name, filter := range map[string]func(*App){
		"search":  func(a *App) { a.ui.searchBuffer().InsertText("zebra") },
		"tag":     func(a *App) { a.ui.setTagFilter("zebra") },
		"project": func(a *App) { a.ui.setProjectFilter("proj-other") },
	} {
		t.Run(name, func(t *testing.T) {
			a, ctx := newInvariantsTestApp(t), context.Background()
			disableUnifiedChecklistsForLegacyTest(t, a)
			add := func(kind, id string, props map[string]any) {
				t.Helper()
				if _, err := a.store.Create(ctx, kind, id, props); err != nil {
					t.Fatal(err)
				}
			}
			add("project", "proj-other", map[string]any{"title": "Other"})
			add("checklist", "cl-zebra", map[string]any{"title": "zebra", "order": 1})
			add("checklist", "cl-trip", map[string]any{"title": "Trip", "order": 2})
			add("checklist_item", "it-second", map[string]any{"title": "Second", "checklistId": "cl-trip", "level": 1, "order": 20})
			add("checklist_item", "it-first", map[string]any{"title": "First", "checklistId": "cl-trip", "level": 1, "order": 10})
			below := a.ui.currentPage()
			filter(a)
			a.reloadCache()

			at := func(step, list, item string, rows int) {
				t.Helper()
				a.refreshCacheIfNeeded()
				f, _ := a.modalFacts(overlayChecklist)
				if !a.ui.checklistModalOpen() || a.ui.currentPage() != below || f.Extra["checklistId"] != list || f.Focused.Title() != item || f.Cursor.Size != rows {
					t.Fatalf("%s: page=%s list=%q item=%q rows=%d, want page=%s list=%q item=%q rows=%d",
						step, a.ui.currentPage(), f.Extra["checklistId"], f.Focused.Title(), f.Cursor.Size, below, list, item, rows)
				}
			}
			a.executeBoundAction("checklist.new_modal", map[string]any{"id": "cl-trip"})
			at("opened by id", "cl-trip", "First", 2)

			a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
			typeKeysForTest(a, "Between")
			a.HandleKeyForTest(keymap.Key{Name: "esc"})
			at("after o", "cl-trip", "Between", 3)
			a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
			at("the row below the new one", "cl-trip", "Second", 3)
			a.HandleKeyForTest(keymap.Key{Name: "esc"})

			pressChecklistModalKey(a)
			f, _ := a.modalFacts(overlayChecklist)
			quick := f.Extra["checklistId"]
			if quick == "" || quick == "cl-trip" || quick == "cl-zebra" {
				t.Fatalf("t c shows %q, not a new checklist", quick)
			}
			typeKeysForTest(a, "Milk")
			a.HandleKeyForTest(keymap.Key{Name: "esc"})
			at("after esc", quick, "Milk", 1)
		})
	}
}

// Cleaning blank rows from the modal, for instance with its command line, keeps to the checklist it shows.
func TestChecklistModalWhitespaceKeepsToItsOwnChecklist(t *testing.T) {
	a, ctx := newInvariantsTestApp(t), context.Background()
	disableUnifiedChecklistsForLegacyTest(t, a)
	add := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := a.store.Create(ctx, kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	for _, cl := range []string{"cl-shown", "cl-other"} {
		add("checklist", cl, map[string]any{"title": cl})
		for i, title := range []string{"First", "", "", "Last"} {
			add("checklist_item", cl+"-"+string(rune('a'+i)), map[string]any{"title": title, "checklistId": cl, "level": 1, "order": 10 * (i + 1)})
		}
	}
	a.reloadCache()
	a.executeBoundAction("checklist.new_modal", map[string]any{"id": "cl-shown"})
	a.executeBoundAction("checklist.consolidate_whitespace", nil)
	items, err := a.store.List(ctx, domain.Query{Kind: "checklist_item", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	left := map[string]int{}
	for _, it := range items {
		if !it.BoolProp("archived") {
			left[it.StringProp("checklistId")]++
		}
	}
	if left["cl-shown"] != 3 || left["cl-other"] != 4 {
		t.Fatalf("rows left = %v, want 3 in cl-shown and 4 in cl-other", left)
	}
}
