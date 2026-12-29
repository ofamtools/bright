package astra

import (
	"ofam.dev/mabuchii/internal/proto"
	"strings"
	"testing"
	"time"
)

func expect(t *testing.T, c proto.Component, words ...string) {
	t.Helper()
	screen := snapshot(c, 80, 24)
	for _, word := range words {
		if !strings.Contains(screen, word) {
			t.Fatalf("missing %q in\n%s", word, screen)
		}
	}
}
func TestReconnect(t *testing.T) {
	c := transfer()
	advance := func() {
		for range 100 {
			c.Tick(time.Time{})
		}
	}
	advance()
	expect(t, c, "Disconnected", "48 / 96")
	press(c, "r")
	expect(t, c, "Receiving", "48 / 96")
	advance()
	expect(t, c, "Verified", "96 / 96", "1 retry")
}
func TestPoolSelection(t *testing.T) {
	c := pools()
	press(c, "enter", "r", "e", "p", "enter")
	expect(t, c, "512 MiB")
	press(c, "esc", "esc", "esc", "down", "up", "enter", "enter")
	expect(t, c, "512 MiB")
}

func TestCatalogRefinement(t *testing.T) {
	c := catalog()
	press(c, "]", "/", "r", "e", "p", "+", "l", "i", "n")
	expect(t, c, "Replay notes", "1 of 1")
	press(c, "z")
	expect(t, c, "No matching documents")
	press(c, "esc")
	expect(t, c, "1–6 of 12")
}
func TestDocumentDraft(t *testing.T) {
	c := newDoc()
	press(c, "ctrl+s")
	expect(t, c, "Enter a title")
	press(c, "界", "面", "tab", "right", "tab", "space", "enter")
	expect(t, c, "界面", "Decision", "pinned")
	press(c, "esc", "ctrl+s")
	expect(t, c, "Saved Decision and pinned", "界面")
}

func TestLinkedEdit(t *testing.T) {
	c := ofamSet().New[1]()
	press(c, "/", "a", "t", "l", "enter", ".", "g", "o", "d", "o", "c")
	expect(t, c, "No matches")
	press(c, "esc", ".", "g", "o", "h", "a", "n", "d", "enter", "p", "enter", "!", "enter", "esc", "esc")
	expect(t, c, "Atlas · replay")
	press(c, ".")
	expect(t, c, "Reconnect handoff!")
}

func TestReferenceChoice(t *testing.T) {
	c := ofamSet().New[3]()
	press(c, "k", "enter", "t", "e", "r", "m", "enter")
	expect(t, c, "Saved Reviewer · Terminal polish")
	press(c, "esc", ".", "g", "o", "p", "o", "l", "enter")
	expect(t, c, "Queue", "Terminal polish")
}
