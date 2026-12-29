// Package ui is the chrome that the Pageton screens share: one header line, one
// status line with fixed zones, aligned table columns, the keys overlay and the
// designed empty state. It holds no sample data and no rule of one screen.
package ui

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

// Margin is the space kept free at the left and right edge.
const Margin = 2

// Tone is how much the state of the screen needs the reader.
type Tone int

const (
	Calm Tone = iota
	Busy
	Warn
	Fail
)

// Status is the content of the status line: the state at the left, then what
// the view wants the reader to know. Spin picks the spinner frame of Busy.
type Status struct {
	Tone    Tone
	State   string
	Context string
	Spin    int
}

// Sign returns the symbol and colour of a tone, so that no state is told by colour alone.
func Sign(p kit.Pen, t Tone, spin int) (string, vt.Color) {
	c := p.Pal()
	switch t {
	case Busy:
		return kit.Spinner(spin), c.Cyan
	case Warn:
		return "!", c.Amber
	case Fail:
		return "✗", c.Rose
	}
	return "●", c.Emerald
}

// Shell draws the header and the status line and returns the pen of the body
// between them. A toast, while shown, takes the right zone of the status line.
func Shell(p kit.Pen, title, where string, st Status, toast *kit.Toast) kit.Pen {
	c := p.Pal()
	x := p.Bold(Margin, 0, title, c.Text)
	if room := p.W() - x - 2 - Margin; room > 8 {
		p.Right(x+2, 0, room, where, c.TextDim)
	}
	bar := p.Block(0, p.H()-1, p.W(), 1, c.Surface)
	end := bar.W() - Margin
	if toast != nil && toast.Shown() {
		zone := kit.Clamp(bar.W()/2-4, 16, 46)
		end -= zone + 2
		toast.Draw(bar, end+2, 0, zone)
	}
	sign, ink := Sign(p, st.Tone, st.Spin)
	x = bar.Put(Margin, 0, sign+" ", ink)
	x = bar.Sub(0, 0, end, 1).Bold(x, 0, st.State, c.Text)
	if st.Context != "" && end-x > 8 {
		x = bar.Put(x, 0, " │ ", c.Border)
		bar.Cell(x, 0, end-x, st.Context, c.TextDim)
	}
	return p.Sub(Margin, 2, p.W()-2*Margin, p.H()-3)
}

// Empty is the designed empty state: what would be here and what to do next,
// in the middle of the pen.
func Empty(p kit.Pen, title string, lines ...string) {
	w := kit.Width(title)
	for _, l := range lines {
		w = max(w, kit.Width(l))
	}
	x := max((p.W()-w)/2, 0)
	y := max((p.H()-len(lines)-2)/2, 0)
	p.Bold(x, y, title, p.Pal().Text)
	for i, l := range lines {
		p.Put(x, y+2+i, l, p.Pal().TextDim)
	}
}

// Meter draws a bar w cells wide, filled to frac.
func Meter(p kit.Pen, x, y, w int, frac float64, fg vt.Color) int {
	if w < 1 {
		return x
	}
	full := kit.Clamp(int(frac*float64(w)+0.5), 0, w)
	p.Put(x, y, strings.Repeat("█", full), fg)
	p.Put(x+full, y, strings.Repeat("░", w-full), p.Pal().Border)
	return x + w
}

// Skeleton draws the outline of a value that is still loading.
func Skeleton(p kit.Pen, x, y, w int) {
	if w > 0 {
		p.Put(x, y, strings.Repeat("░", w), p.Pal().Border)
	}
}

// Count writes n with thousands separators.
func Count(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Span writes minutes as the two largest units: 35m, 1h 35m, 2d 1h.
func Span(mins int) string {
	switch {
	case mins < 60:
		return strconv.Itoa(mins) + "m"
	case mins < 24*60:
		return strconv.Itoa(mins/60) + "h " + strconv.Itoa(mins%60) + "m"
	}
	return strconv.Itoa(mins/1440) + "d " + strconv.Itoa(mins%1440/60) + "h"
}

// Clock writes seconds as 2m 28s.
func Clock(secs int) string {
	if secs < 60 {
		return strconv.Itoa(secs) + "s"
	}
	return strconv.Itoa(secs/60) + "m " + strconv.Itoa(secs%60) + "s"
}

// Words writes a stored state such as needs_input the way a reader says it.
func Words(s string) string { return strings.ReplaceAll(s, "_", " ") }

// Plural writes "1 task" or "3 tasks".
func Plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return Count(n) + " " + one + "s"
}
