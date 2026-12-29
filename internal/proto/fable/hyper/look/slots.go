// Package look holds what the screens of the Hyperskills set share: semantic
// colour slots, the shell with its help sheet and too-small state, status marks
// and small charts. It holds no sample data.
package look

import (
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

// Slots names colours by meaning, so no screen picks a theme value itself.
// Every slot is paired with a word or a shape where it is used.
type Slots struct {
	Text, Muted, Faint, Line vt.Color
	OK, Warn, Err, Info      vt.Color
}

// Of maps the palette of the pen to the slots.
func Of(p kit.Pen) Slots {
	c := p.Pal()
	return Slots{
		Text: c.Text, Muted: c.TextDim, Faint: c.Muted, Line: c.Border,
		OK: c.Emerald, Warn: c.Amber, Err: c.Rose, Info: c.Cyan,
	}
}

// State gives a status word its shape and colour. What needs nobody stays quiet.
func State(p kit.Pen, word string) (string, vt.Color) {
	s := Of(p)
	switch word {
	case "passing", "passed", "done", "merged", "ok":
		return "✓", s.OK
	case "failing", "failed", "blocked", "error":
		return "✗", s.Err
	case "running", "working", "in_progress":
		return "●", s.Info
	case "review", "needs_input", "waiting", "warn":
		return "◆", s.Warn
	}
	return "○", s.Muted
}

// Mark draws the cursor mark of a row in two cells and returns the next x.
// The shape shows the cursor without colour; the colour shows who has the keys.
// active says whether the panel of the row has them.
func Mark(p kit.Pen, x, y int, here, active bool) int {
	if here {
		ink := Of(p).Muted
		if active {
			ink = p.Focus()
		}
		p.Bold(x, y, "▸", ink)
	}
	return x + 2
}
