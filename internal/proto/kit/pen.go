// Package kit is the drawing kit that prototype sets can share: a clipped pen, frames,
// reverse-video selection, windowed cursors, text input, toasts, status words,
// the hint bar, the too-small state and the component plumbing. It holds no
// rule of one design skill and no sample data.
package kit

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// Pen draws in coordinates relative to its rect and never outside it.
type Pen struct {
	s    *render.Screen
	r    render.Rect
	pal  render.Palette
	live bool
	bg   vt.Color
	ink  vt.Color // when attr is set, the one colour of a selected row
	attr vt.Attr
}

func (p Pen) W() int              { return p.r.W }
func (p Pen) H() int              { return p.r.H }
func (p Pen) Pal() render.Palette { return p.pal }

// Live reports whether the component has the keyboard.
func (p Pen) Live() bool { return p.live }

// Focus is the keyboard-focus colour, or a quiet stand-in when not live.
func (p Pen) Focus() vt.Color {
	if p.live {
		return p.pal.Focus
	}
	return p.pal.TextDim
}

// Sub returns the part of the pen inside the given rect.
func (p Pen) Sub(x, y, w, h int) Pen {
	x, y = Clamp(x, 0, p.r.W), Clamp(y, 0, p.r.H)
	w, h = Clamp(w, 0, p.r.W-x), Clamp(h, 0, p.r.H-y)
	p.r = render.Rect{X: p.r.X + x, Y: p.r.Y + y, W: w, H: h}
	return p
}

func (p Pen) fill() {
	fg := p.pal.Text
	if p.attr != 0 {
		fg = p.ink
	}
	p.s.FillRect(p.r, ' ', fg, p.bg, p.attr)
}

// Select returns row y as the selection: reverse video when its owner has the
// keyboard, a quiet band otherwise, so the two differ without colour too.
func (p Pen) Select(y int, active bool) Pen {
	row := p.Sub(0, y, p.r.W, 1)
	if active && p.live {
		row.ink, row.attr = p.pal.Focus, vt.AttrReverse
	} else {
		row.bg = p.pal.SurfaceHi
	}
	row.fill()
	return row
}

// Attr draws s, ending in an ellipsis at the right edge, and returns the next x.
func (p Pen) Attr(x, y int, s string, fg vt.Color, a vt.Attr) int {
	if y < 0 || y >= p.r.H || x < 0 || x >= p.r.W {
		return x + Width(s)
	}
	if p.attr != 0 {
		fg, a = p.ink, a&^vt.AttrDim|p.attr
	}
	return p.s.DrawTruncated(p.r.X+x, p.r.Y+y, p.r.W-x, s, fg, p.bg, a) - p.r.X
}

func (p Pen) Put(x, y int, s string, fg vt.Color) int  { return p.Attr(x, y, s, fg, 0) }
func (p Pen) Bold(x, y int, s string, fg vt.Color) int { return p.Attr(x, y, s, fg, vt.AttrBold) }

// Cell draws s in a column w cells wide and returns the column's end.
func (p Pen) Cell(x, y, w int, s string, fg vt.Color) int {
	if w > 0 {
		p.Put(x, y, Cut(s, w), fg)
	}
	return x + max(w, 0)
}

// Right draws s flush right in a column w cells wide.
func (p Pen) Right(x, y, w int, s string, fg vt.Color) int {
	s = Cut(s, w)
	p.Put(x+max(w-Width(s), 0), y, s, fg)
	return x + max(w, 0)
}

// Rule draws a quiet line across row y.
func (p Pen) Rule(y int) { p.Put(0, y, strings.Repeat("─", p.r.W), p.pal.Border) }

// Cursor shows the hardware cursor, only while live.
func (p Pen) Cursor(x, y int) {
	if p.live && x >= 0 && y >= 0 && x < p.r.W && y < p.r.H {
		p.s.SetCursor(p.r.X+x, p.r.Y+y, true)
	}
}

// Box is the glyphs of one border style.
type Box struct{ tl, tr, bl, br, h, v string }

var (
	BoxLight = Box{"┌", "┐", "└", "┘", "─", "│"}
	BoxHeavy = Box{"┏", "┓", "┗", "┛", "━", "┃"}
	BoxRound = Box{"╭", "╮", "╰", "╯", "─", "│"}
)

// Frame borders the pen's whole rect and returns the pen inside it.
func (p Pen) Frame(b Box, fg vt.Color) Pen {
	w, h := p.r.W, p.r.H
	if w < 2 || h < 2 {
		return p.Sub(0, 0, 0, 0)
	}
	p.Put(0, 0, b.tl+strings.Repeat(b.h, w-2)+b.tr, fg)
	p.Put(0, h-1, b.bl+strings.Repeat(b.h, w-2)+b.br, fg)
	for y := 1; y < h-1; y++ {
		p.Put(0, y, b.v, fg)
		p.Put(w-1, y, b.v, fg)
	}
	return p.Sub(1, 1, w-2, h-2)
}

// Block fills the given rect with bg and returns a pen that draws on it.
func (p Pen) Block(x, y, w, h int, bg vt.Color) Pen {
	b := p.Sub(x, y, w, h)
	b.bg = bg
	b.fill()
	return b
}

// Panel draws a titled border, heavy when focused, and returns the padded inside.
func (p Pen) Panel(title, right string, focused bool) Pen {
	var in Pen
	fg, attr := p.pal.TextDim, vt.Attr(0)
	if focused {
		in = p.Frame(BoxHeavy, p.Focus())
		fg, attr = p.pal.Text, vt.AttrBold
	} else {
		in = p.Frame(BoxLight, p.pal.Border)
	}
	if p.r.W > 6 {
		p.Sub(2, 0, p.r.W-4, 1).Attr(0, 0, " "+title+" ", fg, attr)
	}
	if n := Width(right) + 2; right != "" && p.r.W > n+Width(title)+8 {
		p.Put(p.r.W-n-2, 0, " "+right+" ", p.pal.TextDim)
	}
	return in.Sub(1, 0, in.W()-2, in.H())
}

// Modal clears a block slightly above the centre, borders it and returns the inside.
func (p Pen) Modal(w, h int, title string) Pen {
	w, h = min(w, p.r.W), min(h, p.r.H)
	m := p.Block((p.r.W-w)/2, max((p.r.H-h)/2-1, 0), w, h, p.pal.Surface)
	return m.Panel(title, "", true)
}

// Width is the terminal cell width of s.
func Width(s string) int { return runewidth.StringWidth(s) }

// Cut truncates s to at most w cells.
func Cut(s string, w int) string {
	if w < 1 {
		return ""
	}
	if Width(s) > w {
		return runewidth.Truncate(s, w, "…")
	}
	return s
}

// Pad truncates or pads s to exactly w cells.
func Pad(s string, w int) string {
	s = Cut(s, w)
	return s + strings.Repeat(" ", max(w-Width(s), 0))
}

func Clamp(v, lo, hi int) int { return min(max(v, lo), max(hi, lo)) }
