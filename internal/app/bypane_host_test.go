package app

import (
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page/picker"
)

// The setting takes the By pane page out of the page picker and the pins. Its command opens
// it either way, the hints name no key that the page takes, and enter on the questions badge
// lands on the Decisions page, on that decision.
func TestByPanePageItsSettingAndTheQuestionsBadge(t *testing.T) {
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "prompt": "Make the cart.", "response": "The cart is made."})
	u.add("document", "doc-1", map[string]any{"title": "Cart notes", "paneId": "pane-a"})
	u.add("document", "doc-2", map[string]any{"title": "Cart plan", "paneId": "pane-a"})
	u.add("question", "ques-1", map[string]any{"title": "Ship it today?", "status": "open", "direction": "from_agent", "paneId": "pane-a"})

	for _, on := range []bool{false, true} {
		u.set("setting", domain.ByPanePageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		pins := slices.ContainsFunc(u.a.pagePinItems(), func(it picker.Item) bool { return it.ID == "by_pane" })
		u.press("g", "j")
		picks := slices.ContainsFunc(u.choices(), func(it picker.Item) bool { return it.ID == "page:by_pane" })
		u.press("esc", "esc") // leaves the filter, then the picker
		if pins != on || picks != on {
			t.Errorf("setting %v: in the pins %v, in the picker %v", on, pins, picks)
		}
	}

	if err := u.a.runAction("ui.page.by_pane", nil); err != nil {
		t.Fatal(err)
	}
	if got := u.screen(); !strings.Contains(got, "NEEDS YOU") || !strings.Contains(got, "1 decision") || !strings.Contains(got, "The cart is made.") {
		t.Fatalf("the page shows the pane, its badge and the last exchange:\n%s", got)
	}
	u.wantFocused("pane", "pane-a")
	// The page takes enter, a and f itself, so no hint names what they do on other pages.
	if got := u.screen(); strings.Contains(got, "enter attach") || strings.Contains(got, "a attach") || strings.Contains(got, "cycle view") {
		t.Errorf("a hint names a key that does something else on this page:\n%s", got)
	}
	u.press("g", "j", "b", "y", " ", "p", "a", "n", "e", "enter")
	if got := u.screen(); u.a.ui.page != pageByPane || !strings.Contains(got, "Page -> By pane") {
		t.Errorf("the page picker opens the page and names it in the status line:\n%s", got)
	}
	u.press("enter", "k", "enter")
	if u.a.ui.page != pageQuestions {
		t.Fatalf("enter on the questions badge opened %q:\n%s", u.a.ui.page, u.screen())
	}
	u.wantFocused("question", "ques-1")
	u.press("ctrl+o", "l", "enter")
	if got := u.choices(); u.a.ui.page != pageByPane || len(got) != 2 || !strings.HasPrefix(got[0].ID, "document:doc-") {
		t.Fatalf("ctrl+o comes back, and l and enter list the pane's two documents: page %q, choices %v", u.a.ui.page, got)
	}
	u.press("esc", "esc", "esc")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["side"] != "panes" {
		t.Fatalf("esc returns to the panes: facts %v", f.Extra)
	}
}
