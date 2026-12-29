package neon

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func renderSnapshot(c proto.Component, w, h int, live bool) string {
	s := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	s.BeginFrame(pal.Bg)
	c.Draw(s, render.Rect{X: 0, Y: 0, W: w, H: h}, pal, live)
	var b strings.Builder
	b.WriteString("+" + strings.Repeat("-", w) + "+\n")
	for y := range h {
		b.WriteByte('|')
		for x := range w {
			cell := s.CellAt(x, y)
			if cell.Width == 0 {
				continue
			}
			r := cell.Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteString("|\n")
	}
	b.WriteString("+" + strings.Repeat("-", w) + "+\n")
	return b.String()
}

func sendKeys(c proto.Component, seq ...string) {
	now := time.Date(2026, 12, 21, 4, 10, 0, 0, time.UTC)
	for _, name := range seq {
		var k keymap.Key
		switch name {
		case "enter":
			k = keymap.DecodeKeys([]byte{'\r'})[0]
		case "esc":
			k = keymap.DecodeKeys([]byte{0x1b})[0]
		case "tab":
			k = keymap.DecodeKeys([]byte{'\t'})[0]
		case "space":
			k = keymap.DecodeKeys([]byte{' '})[0]
		case "up":
			k = keymap.DecodeKeys([]byte("\x1b[A"))[0]
		case "down":
			k = keymap.DecodeKeys([]byte("\x1b[B"))[0]
		case "right":
			k = keymap.DecodeKeys([]byte("\x1b[C"))[0]
		case "left":
			k = keymap.DecodeKeys([]byte("\x1b[D"))[0]
		case "backspace":
			k = keymap.DecodeKeys([]byte{0x7f})[0]
		case "ctrl+s":
			k = keymap.DecodeKeys([]byte{0x13})[0]
		case "ctrl+r":
			k = keymap.DecodeKeys([]byte{0x12})[0]
		default:
			k = keymap.DecodeKeys([]byte(name))[0]
		}
		c.Handle(k)
		now = now.Add(200 * time.Millisecond)
		c.Tick(now)
	}
}

func TestVisualInspect(t *testing.T) {
	if testing.Short() {
		return
	}
	for _, set := range Sets() {
		for _, build := range set.New {
			c := build()
			snap80 := renderSnapshot(c, 80, 24, true)
			snap120 := renderSnapshot(c, 120, 36, true)
			if strings.TrimSpace(snap80) == "" || strings.TrimSpace(snap120) == "" {
				t.Fatalf("%s/%s produced empty snapshot", set.SkillID, c.Title())
			}
			if os.Getenv("NEON_DUMP") == set.SkillID || os.Getenv("NEON_DUMP") == "all" {
				t.Logf("\n=== %s :: %s (%s) [80x24] ===\n%s", set.SkillID, c.Title(), c.Kind(), snap80)
				t.Logf("\n=== %s :: %s (%s) [120x36] ===\n%s", set.SkillID, c.Title(), c.Kind(), snap120)
				sendKeys(c, "j", "tab", "enter")
				t.Logf("\n=== %s :: %s (%s) AFTER j,tab,enter [80x24] ===\n%s", set.SkillID, c.Title(), c.Kind(), renderSnapshot(c, 80, 24, true))
			}
			_ = fmt.Sprintf("%s %s", set.SkillID, c.Title())
			_ = vt.ColorDefault
		}
	}
}
