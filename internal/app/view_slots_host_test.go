package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
)

// The page of a view lists its slots. Enter on one offers what it could show, a wrong text
// is asked again with what is wrong, and a record can be tried on.
func TestAViewsPageChangesItsSlots(t *testing.T) {
	a, st := viewRig(t)
	set := func(action string, args map[string]any) {
		t.Helper()
		if err := a.runAction(action, args); err != nil {
			t.Fatal(err)
		}
		a.refreshCacheIfNeeded()
	}
	slot := func() any {
		rec, _ := st.Get(context.Background(), domain.Ref{Kind: "view", ID: "task.show"})
		return domain.FormatValue(rec.Props["layout"])
	}
	a.openRecordShow(domain.Ref{Kind: "view", ID: "task.show"})
	wants(t, frame(a), []string{"SLOTS (", "heading", "title"})

	set("ui.view.change_slot", map[string]any{"view": "task.show", "slot": "title"})
	items := pickerItems(a)
	if len(items) < 8 || items[0].ID != "value" {
		t.Fatalf("the slot offers %+v", items)
	}
	pickFocused(a)
	found := false
	for _, it := range pickerItems(a) {
		found = found || it.ID == "projectId.title"
	}
	if !found {
		t.Fatalf("no property behind a reference in %+v", pickerItems(a))
	}
	for _, r := range "projectId.title" {
		press(a, string(r))
	}
	pickFocused(a)
	if got := slot().(string); !strings.Contains(got, "projectId.title") {
		t.Fatalf("the slot was not changed: %s", got)
	}

	before := slot()
	a.askSlotText("Text", "", "", "", func(text string) error {
		return a.runAction("view.set", map[string]any{"view": "task.show", "slot": "title", "text": text})
	})
	for _, r := range "{titel}" {
		press(a, string(r))
	}
	press(a, "enter")
	wants(t, frame(a), []string{`unknown property "titel"`})
	if slot() != before {
		t.Fatal("a wrong text was saved")
	}
	press(a, "esc", "esc")

	set("ui.view.try_on", map[string]any{"view": "record.show", "kind": "task", "id": "task-1"})
	wants(t, frame(a), []string{"Ship the view record", "PROPERTIES"}, "SUBTASKS (")
}

// g E opens the view that draws what is in front: the record page or a card of a turn, and
// says so when there is none. / finds a slot there, and esc keeps the cursor on it.
func TestTheViewOfWhatIsInFront(t *testing.T) {
	a, st := viewRig(t)
	at := func(step, want string) {
		t.Helper()
		if ref := a.showRef(); !a.ui.onPage(pageShow) || ref.String() != want {
			t.Fatalf("%s: page %s shows %s, want %s\n%s", step, a.ui.page, ref, want, frame(a))
		}
	}
	press(a, "g", "E")
	at("a task's page", "view:task.show")
	press(a, "/")
	for _, r := range "projectId.title" {
		press(a, string(r))
	}
	press(a, "enter")
	wants(t, frame(a), []string{"/ projectId.title  2 of ", "projectId.title"}, "Cycle Status")
	press(a, "esc")
	wants(t, frame(a), []string{"Cycle Status"}, "esc shows all")
	press(a, "enter")
	wants(t, frame(a), []string{"task.show · project"})
	press(a, "esc", "esc")

	mustCreate(t, st, "turn", "turn-1", map[string]any{"prompt": "Why?", "response": "Because.", "status": "done", "taskId": "task-1"})
	a.refreshCacheIfNeeded()
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.Open("task-1"))
	press(a, "g", "E")
	wants(t, frame(a), []string{"no view draws this"})
	a.tell(pageTasks, tasks.FocusHub(4))
	if rec, _ := a.focusedRecord(); rec.Kind != "turn" {
		t.Fatalf("focused %s, want the turn\n%s", rec.Ref(), frame(a))
	}
	press(a, "g", "E")
	at("a turn's card", "view:turn.card")
	press(a, "backspace")
	if rec, _ := a.focusedRecord(); !a.ui.onPage(pageTasks) || rec.ID != "turn-1" {
		t.Fatalf("backspace went to %s of page %s, want the turn in Tasks", rec.Ref(), a.ui.page)
	}

	// The modals have E, because g goes to their top. What closed is not in front any more.
	turn, _ := a.lib.storedRecord(domain.Ref{Kind: "turn", ID: "turn-1"})
	for _, modal := range []overlayKind{overlayCard, overlaySummary} {
		a.ui.page = pageFeed
		a.openModal(modal, page.Show{Record: turn})
		press(a, "E")
		at("the modal "+string(modal), "view:turn.open")
		if a.ui.hasOverlay() {
			t.Errorf("the modal %s is still open", modal)
		}
	}

	// Activity draws a turn twice: its row and the detail beside it.
	a.openHostedPage(pageActivity, page.Show{Record: turn})
	frame(a)
	press(a, "g", "E")
	if got := pickerItems(a); len(got) != 2 || got[0].ID != "turn.line" || got[1].ID != "turn.open" {
		t.Fatalf("views of an Activity row: %+v\n%s", got, frame(a))
	}
	pickFocused(a)
	at("the row in Activity", "view:turn.line")
}
