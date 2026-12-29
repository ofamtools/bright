package fable

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

var showRaw = map[string]string{
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D", "home": "\x1b[H", "end": "\x1b[F",
	"pgup": "\x1b[5~", "pgdn": "\x1b[6~", "enter": "\r", "esc": "\x1b", "tab": "\t", "backtab": "\x1b[Z",
	"space": " ", "backspace": "\x7f",
}

// TestShow prints components as text for eyeballing:
//
//	FABLE_SHOW="create-agent-tui/page 120x36 h e l l o enter t30" go test -run TestShow -v
//
// Tokens after the size are keys; tN runs N ticks of 100ms; "text:words" types a string.
func TestShow(t *testing.T) {
	spec := strings.Fields(os.Getenv("FABLE_SHOW"))
	if len(spec) < 2 {
		t.Skip("set FABLE_SHOW")
	}
	skill, kind, _ := strings.Cut(spec[0], "/")
	var w, h int
	fmt.Sscanf(spec[1], "%dx%d", &w, &h)
	live := os.Getenv("FABLE_LIVE") != "0"
	for _, set := range Sets() {
		if set.SkillID != skill && !strings.Contains(set.SkillID, skill) {
			continue
		}
		for _, build := range set.New {
			c := build()
			if string(c.Kind()) != kind && kind != "all" {
				continue
			}
			now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
			for _, tok := range spec[2:] {
				if n, err := strconv.Atoi(strings.TrimPrefix(tok, "t")); err == nil && strings.HasPrefix(tok, "t") && len(tok) > 1 {
					for range n {
						now = now.Add(100 * time.Millisecond)
						c.Tick(now)
					}
					continue
				}
				raw, ok := showRaw[tok]
				if rest, isText := strings.CutPrefix(tok, "text:"); isText {
					raw, ok = strings.ReplaceAll(rest, "_", " "), true
				}
				if rest, ctrl := strings.CutPrefix(tok, "ctrl+"); ctrl {
					raw, ok = string(rune(rest[0]-'a'+1)), true
				}
				if !ok {
					raw = tok
				}
				for _, k := range keymap.DecodeKeys([]byte(raw)) {
					c.Handle(k)
				}
			}
			fmt.Println(showText(c, w, h, live))
		}
	}
}

func showText(c proto.Component, w, h int, live bool) string {
	s := render.NewScreen(w, h)
	s.BeginFrame(vt.ColorDefault)
	c.Draw(s, render.Rect{W: w, H: h}, render.DefaultPalette(), live)
	var b strings.Builder
	fmt.Fprintf(&b, "┌─ %s · %s · %dx%d %s\n", c.Kind(), c.Title(), w, h, strings.Repeat("─", max(w-30, 0)))
	for y := range h {
		b.WriteString("│")
		for x := range w {
			cell := s.CellAt(x, y)
			switch {
			case cell.Width == 0:
			case cell.Rune == 0:
				b.WriteRune(' ')
			default:
				b.WriteRune(cell.Rune)
			}
		}
		b.WriteString("│\n")
	}
	var hs []string
	for _, hint := range c.Hints() {
		hs = append(hs, hint.Key+" "+hint.Label)
	}
	cx, cy, on := s.Cursor()
	fmt.Fprintf(&b, "└─ hints: %s   cursor=%v@%d,%d\n", strings.Join(hs, " · "), on, cx, cy)
	return b.String()
}
