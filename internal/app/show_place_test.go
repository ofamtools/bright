package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// A link goes to the page that the noun names, and showPages changes that for one page.
func TestALinkOpensWhereItsNounSays(t *testing.T) {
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
		h.a.openShowPage(h.get(dotsPeer.Kind, dotsPeer.ID))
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

func TestADotOpensWhereItsNounSays(t *testing.T) {
	h := newDotsUI(t)
	for _, place := range []string{"tasks", domain.HomeShow} {
		if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "noun", ID: "task"}, domain.OpensOnProp, place); err != nil {
			t.Fatal(err)
		}
		h.on(pageTasks, dotsOwner)
		h.focusDot(dotsPeer)
		h.press("enter")
		h.wantNoDot()
		got := h.a.showRef()
		if place != domain.HomeShow {
			rec, _ := h.a.focusedRecord()
			got = rec.Ref()
		}
		if h.a.ui.currentPage() != pageID(place) || got != dotsPeer {
			t.Fatalf("on %s with %s, want the task on %s", h.a.ui.currentPage(), got, place)
		}
	}
}
