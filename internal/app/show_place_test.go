package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// A link goes to the page that the noun names, and showPages changes that for one page.
func TestADotOpensWhereItsNounSays(t *testing.T) {
	h := newDotsUI(t)
	set := func(key string, value any) {
		t.Helper()
		if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "noun", ID: "task"}, key, value); err != nil {
			t.Fatal(err)
		}
		h.screen()
	}
	open := func() {
		t.Helper()
		h.on(pageTasks, dotsOwner)
		h.focusDot(dotsPeer)
		h.press("enter")
	}
	set(domain.ShowPageProp, "tasks")
	open()
	if rec, _ := h.a.focusedRecord(); h.a.ui.page != pageTasks || rec.Ref() != dotsPeer {
		t.Fatalf("on %s with %s, want the task on Tasks", h.a.ui.page, rec.Ref())
	}
	set(domain.ShowPagesProp, map[string]any{"tasks": "show"})
	open()
	if h.a.ui.page != pageShow || h.a.showRef() != dotsPeer {
		t.Fatalf("on %s, want the record page of the task", h.a.ui.page)
	}
}
