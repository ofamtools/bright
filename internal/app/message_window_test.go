package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMessageGoesToAnotherPane(t *testing.T) {
	r := newQueueRig(t)
	id := r.sendAsAgent("for somebody else")
	r.a.refreshCacheIfNeeded()
	if _, _, err := r.a.reviewMessages("worker"); err != nil {
		t.Fatal(err)
	}
	r.keys("t")
	if got := r.screen(); !strings.Contains(got, "Which agent gets") || !strings.Contains(got, "Other") {
		t.Fatalf("no choice of panes:\n%s", got)
	}
	pickFocused(r.a)
	r.state(id, domain.MessageSent)
	if text, _ := r.panes.SnapshotText("other"); !strings.Contains(text, "for somebody else") {
		t.Fatalf("the other pane shows:\n%s", text)
	}
}

func TestMessageTextScrollsWithTheKeys(t *testing.T) {
	r := newQueueRig(t)
	r.sendAsAgent("first line\n" + strings.Repeat("more\n", 60) + "last line")
	r.a.refreshCacheIfNeeded()
	if _, _, err := r.a.reviewMessages("worker"); err != nil {
		t.Fatal(err)
	}
	r.screen()
	r.keys("enter")
	r.screen()
	r.keys("G")
	if got := r.screen(); !strings.Contains(got, "last line") {
		t.Fatalf("the end of the text:\n%s", got)
	}
}
