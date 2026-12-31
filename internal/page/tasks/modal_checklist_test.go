package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestTasksModalChecklistSidebarSwitchAndChecklistItems(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.records["checklist"] = []domain.Record{
		rec("checklist", domain.DefaultTasksChecklistID, map[string]any{"title": "Tasks", "isDefault": true, "pinned": true, "order": 0}),
		rec("checklist", "cl-rel", map[string]any{"title": "Release Prep", "icon": "🚀", "states": []string{"todo", "doing", "done"}, "order": 1}),
	}
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Main task", "status": "todo", "level": 1}),
	}
	s.records["checklist_item"] = []domain.Record{
		rec("checklist_item", "ci1", map[string]any{"title": "Tag release", "checklistId": "cl-rel", "state": "todo", "level": 1, "order": 10}),
		rec("checklist_item", "ci2", map[string]any{"title": "Sign binary", "checklistId": "cl-rel", "state": "done", "level": 1, "order": 20}),
	}

	modal.Do(page.Show{}, s)
	scr := renderScreen(modal, s, 100, 26)
	txt := screenPlain(scr)
	if !strings.Contains(txt, "LISTS") || !strings.Contains(txt, "Release") || !strings.Contains(txt, "1/2") || !strings.Contains(txt, "Main task") {
		t.Fatalf("expected modal Lists sidebar + default Tasks list:\n%s", txt)
	}
	if strings.Contains(txt, "Tag release") {
		t.Fatalf("default Tasks checklist should not mix in Release Prep items:\n%s", txt)
	}

	// Focus sidebar with h (Column -1), select Release Prep (index 1), enter items with l (Column +1).
	modal.Do(page.Column{Step: -1}, s)
	if f := modal.Facts(s); f.Extra["listsFocus"] != "true" || f.Focused.Kind != "checklist" {
		t.Fatalf("expected listsFocus on checklist, got focused=%+v extra=%+v", f.Focused, f.Extra)
	}
	modal.Do(page.Select{Index: 1}, s)
	modal.Do(page.Column{Step: 1}, s)
	f := modal.Facts(s)
	if f.Extra["checklistId"] != "cl-rel" || f.Focused.Kind != "checklist_item" || f.Focused.ID != "ci1" || f.NewKind != "checklist_item" {
		t.Fatalf("expected Release Prep checklist_item focused, got focused=%+v newKind=%q extra=%+v", f.Focused, f.NewKind, f.Extra)
	}

	scrRel := renderScreen(modal, s, 100, 26)
	txtRel := screenPlain(scrRel)
	if !strings.Contains(txtRel, "Release Prep") || !strings.Contains(txtRel, "Tag release") || !strings.Contains(txtRel, "Sign binary") {
		t.Fatalf("expected Release Prep header and checklist_items:\n%s", txtRel)
	}

	// Inserting below on a checklist_item-backed list emits page.Create{Kind: "checklist_item"}.
	effs := modal.Do(page.Command{Name: "insert_below"}, s)
	var created page.Create
	foundCreate := false
	for _, ef := range effs {
		if cr, ok := ef.(page.Create); ok {
			created, foundCreate = cr, true
		}
	}
	if !foundCreate || created.Kind != "checklist_item" || created.Props["checklistId"] != "cl-rel" || created.Props["state"] != "todo" {
		t.Fatalf("expected page.Create checklist_item for cl-rel with state=todo, got %#v", effs)
	}

	// Inline editing a checklist_item patches checklist_item:<id>, never task:<id>.
	modal.Do(page.Command{Name: "edit", Arg: "A"}, s)
	for _, r := range " now" {
		modal.Do(page.Type{Rune: r}, s)
	}
	commitEffs := modal.Do(page.Command{Name: "commit"}, s)
	foundPatch := false
	for _, ef := range commitEffs {
		if pt, ok := ef.(page.Patch); ok && pt.Ref == (domain.Ref{Kind: "checklist_item", ID: "ci1"}) && pt.Props["title"] == "Tag release now" {
			foundPatch = true
		}
	}
	if !foundPatch {
		t.Fatalf("expected Patch on checklist_item:ci1, got %#v", commitEffs)
	}

	// Opt-out setting ui.tasks_modal_checklist_mode=false restores legacy flat all-tasks modal.
	s.flags["ui.tasks_modal_checklist_mode"] = false
	s.records["task"] = append(s.records["task"], rec("task", "t2", map[string]any{"title": "Other list task", "checklistId": "cl-rel", "status": "todo", "level": 1}))
	s.version++
	modal.Do(page.Show{}, s)
	scrOff := renderScreen(modal, s, 100, 26)
	txtOff := screenPlain(scrOff)
	if strings.Contains(txtOff, "LISTS") || !strings.Contains(txtOff, "Main task") || !strings.Contains(txtOff, "Other list task") {
		t.Fatalf("opt-out should restore legacy flat all-tasks modal without sidebar:\n%s", txtOff)
	}
}

func TestTasksModalDefaultsToActiveProjectPinnedChecklist(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.records["setting"] = []domain.Record{
		rec("setting", "project.active", map[string]any{"value": "proj-alpha"}),
	}
	s.records["checklist"] = []domain.Record{
		rec("checklist", domain.DefaultTasksChecklistID, map[string]any{"title": "Tasks", "isDefault": true, "pinned": true, "order": 0}),
		rec("checklist", "cl-alpha", map[string]any{"title": "Alpha Launch", "pinned": true, "projectId": "proj-alpha", "order": 1}),
	}
	s.records["checklist_item"] = []domain.Record{
		rec("checklist_item", "ci-a", map[string]any{"title": "Deploy alpha", "checklistId": "cl-alpha", "state": "open", "level": 1, "order": 10}),
	}
	modal.Do(page.Show{}, s)
	f := modal.Facts(s)
	if f.Extra["checklistId"] != "cl-alpha" || f.Focused.ID != "ci-a" {
		t.Fatalf("expected active project pinned checklist cl-alpha, got focused=%+v extra=%+v", f.Focused, f.Extra)
	}
}

func TestTasksModalChecklistDoneSectionAndHeaderProgress(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.records["checklist"] = []domain.Record{
		rec("checklist", domain.DefaultTasksChecklistID, map[string]any{"title": "Tasks", "isDefault": true, "pinned": true, "order": 0}),
		rec("checklist", "cl-shop", map[string]any{"title": "Groceries", "states": []string{"open", "bought"}, "order": 1}),
	}
	s.records["checklist_item"] = []domain.Record{
		rec("checklist_item", "ci-milk", map[string]any{"title": "Oat milk", "checklistId": "cl-shop", "state": "bought", "level": 1, "order": 10}),
		rec("checklist_item", "ci-bread", map[string]any{"title": "Sourdough", "checklistId": "cl-shop", "state": "open", "level": 1, "order": 20}),
	}

	modal.Do(page.Show{Record: s.records["checklist"][1]}, s)
	scr := renderScreen(modal, s, 100, 26)
	txt := screenPlain(scr)
	if !strings.Contains(txt, "Bought (1)") {
		t.Fatalf("expected custom terminal divider 'Bought (1)' for checklist_item done section:\n%s", txt)
	}
	if !strings.Contains(txt, "✓1/2") {
		t.Fatalf("expected checklist progress '✓1/2' in modal header:\n%s", txt)
	}
	// Open item 'Sourdough' must appear above completed 'Oat milk'.
	if strings.Index(txt, "Sourdough") > strings.Index(txt, "Oat milk") {
		t.Fatalf("expected open checklist_item above completed section:\n%s", txt)
	}

	// Completing the second checklist_item invalidates taskForest and updates progress to ✓2/2.
	s.records["checklist_item"][1].Props["state"] = "bought"
	s.version++
	scrAllDone := renderScreen(modal, s, 100, 26)
	txtAllDone := screenPlain(scrAllDone)
	if !strings.Contains(txtAllDone, "✓2/2") {
		t.Fatalf("expected updated checklist progress '✓2/2' after completing item:\n%s", txtAllDone)
	}
}

func TestTasksModalChecklistItemIndentOutdentLevels(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New()
	s := newFakeSnap()
	s.records["checklist"] = []domain.Record{
		rec("checklist", "cl-nest", map[string]any{"title": "Nested", "states": []string{"open", "done"}, "order": 1}),
	}
	s.records["checklist_item"] = []domain.Record{
		rec("checklist_item", "ci1", map[string]any{"title": "Root", "checklistId": "cl-nest", "state": "open", "level": 1, "order": 10}),
		rec("checklist_item", "ci2", map[string]any{"title": "Child", "checklistId": "cl-nest", "parentId": "ci1", "state": "open", "level": 2, "order": 20}),
		rec("checklist_item", "ci3", map[string]any{"title": "Grandchild", "checklistId": "cl-nest", "parentId": "ci2", "state": "open", "level": 3, "order": 30}),
	}
	modal.Do(page.Show{Record: s.records["checklist"][0]}, s)
	modal.Do(page.Select{Index: 2}, s)
	effs := modal.Do(page.Command{Name: "outdent"}, s)
	var patch page.Patch
	found := false
	for _, ef := range effs {
		if pt, ok := ef.(page.Patch); ok {
			patch, found = pt, true
		}
	}
	if !found || patch.Ref != (domain.Ref{Kind: "checklist_item", ID: "ci3"}) || patch.Props["parentId"] != "ci1" || patch.Props["level"] != 2 || patch.Action != "task.outdent" {
		t.Fatalf("expected outdent patch parentId=ci1 level=2 action=task.outdent, got %#v", effs)
	}
}
