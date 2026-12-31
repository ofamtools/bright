package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// Decisions and My questions are two pages, and the setting brings the one page back.
func TestDecisionsAndMyQuestionsAreTwoPages(t *testing.T) {
	u := newHub(t, 160, 44)
	tabsAtTop(t, u.a)
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.add("decision", "dec-1", map[string]any{"title": "Which tax?", "status": "open", "paneId": "pane-a", "choices": []any{"Old", "New"}, "recommended": "New", "details": "The **new** one is lower."})
	u.add("question", "ques-1", map[string]any{"title": "Why two taxes?", "status": "answered", "questionKind": "my_question", "direction": "from_user", "answer": "Because of the **law**."})
	u.a.refreshCacheIfNeeded()

	u.press("g", "q")
	got := u.screen()
	if u.a.ui.page != pageQuestions || !strings.Contains(got, "[9] Decisions") || !strings.Contains(got, "2  New  suggested") || strings.Contains(got, "Why two taxes?") {
		t.Fatalf("g q shows the decisions, on %q:\n%s", u.a.ui.page, got)
	}
	u.press("enter", "2", "a")
	u.text("from May")
	u.press("ctrl+s")
	dec := u.get("decision", "dec-1")
	if dec.StringProp("status") != "answered" || dec.StringProp("answer") != "New" || dec.StringProp("notes") != "from May" {
		t.Fatalf("the answer was saved as %v:\n%s", dec.Props, u.screen())
	}

	u.press("g", "Q")
	if got := u.screen(); u.a.ui.page != pageMyQuestions || !strings.Contains(got, "Because of the law.") || strings.Contains(got, "Which tax?") {
		t.Fatalf("g Q shows what the owner asked, on %q:\n%s", u.a.ui.page, got)
	}

	u.set("setting", domain.DecisionsPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	for _, key := range []string{"q", "Q"} {
		u.press("g", key)
		if got := u.screen(); u.a.ui.page != pageQuestions || !strings.Contains(got, "[9] Questions") || !strings.Contains(got, "MY QUESTIONS") {
			t.Fatalf("with the setting off g %s must open the one page, on %q:\n%s", key, u.a.ui.page, got)
		}
	}
}
