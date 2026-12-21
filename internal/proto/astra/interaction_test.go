package astra

import (
	"bright/internal/proto"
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
