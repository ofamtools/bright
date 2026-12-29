package gfargo

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

var rawKeys = map[string]string{"enter": "\r", "esc": "\x1b", "tab": "\t", "space": " ", "backspace": "\x7f"}

func shown(c proto.Component) string {
	s := render.NewScreen(80, 24)
	c.Draw(s, render.Rect{W: 80, H: 24}, render.DefaultPalette(), true)
	var b strings.Builder
	for y := range 24 {
		for x := range 80 {
			if r := s.CellAt(x, y).Rune; r != 0 {
				b.WriteRune(r)
			} else if s.CellAt(x, y).Width != 0 {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// drive builds component i of the gfargo set and returns ways to press keys, to
// let time pass and to read the screen.
func drive(i int) (press func(...string), wait func(int), screen func() string) {
	c := Set().New[i]()
	now := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	screen = func() string { return shown(c) }
	press = func(keys ...string) {
		for _, name := range keys {
			raw, ok := rawKeys[name]
			if !ok {
				raw = name
			}
			screen()
			for _, k := range keymap.DecodeKeys([]byte(raw)) {
				c.Handle(k)
			}
		}
	}
	wait = func(tenths int) {
		for range tenths {
			now = now.Add(100 * time.Millisecond)
			c.Tick(now)
		}
	}
	return press, wait, screen
}

func expect(t *testing.T, screen string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(screen, w) {
			t.Errorf("no %q in:\n%s", w, screen)
		}
	}
}

func TestGfargoFlows(t *testing.T) {
	if got, want := len(Set().New), len(proto.Kinds()); got != want {
		t.Fatalf("%d components, want %d", got, want)
	}

	press, _, screen := drive(0) // answer a question, then lose the daemon
	press("2", "enter", "j", "enter")
	expect(t, screen(), "answered pr-babysit", "3 open")
	press("u", "x")
	expect(t, screen(), "4 open", "STALE")

	press, _, screen = drive(1) // mark, delete, undo
	press("j", "space", "j", "space", "d", "y")
	expect(t, screen(), "deleted 2", "10/10")
	press("u")
	expect(t, screen(), "12/12")

	press, wait, screen := drive(2) // cancel a run, then let one pass
	press("r", "esc")
	expect(t, screen(), "run cancelled", "1 check FAIL")
	press("r")
	wait(40)
	expect(t, screen(), "lint passed", "checks pass")

	press, _, screen = drive(3) // removal wants the count
	press("tab", "tab", "tab", "enter", "9", "enter")
	expect(t, screen(), "type 4 to remove")
	press("backspace", "4", "enter")
	expect(t, screen(), "removed 4 worktrees", "0 of 2 go")
	press("u")
	expect(t, screen(), "4 of 6 go")

	press, _, screen = drive(4) // initials rank first
	press(":", "c", "p", "enter")
	expect(t, screen(), "copied daemon-mux")

	press, wait, screen = drive(5) // fail once, retry, finish
	press("enter")
	wait(100)
	expect(t, screen(), "test failed")
	press("r")
	wait(150)
	expect(t, screen(), "released in", "100%")
}
