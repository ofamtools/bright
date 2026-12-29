package opus

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// screenFrame is the same on every screen of this set: a title line, two cells
// of margin, and a status bar with state, context and keys in fixed places.
func screenFrame(c canvas, title []span, note string, state, context []span, hs []proto.Hint, p render.Palette) canvas {
	x := c.right(c.w()-2, 1, tx(note, p.Muted))
	c.spans(2, 1, x-4, title...)

	y := c.h() - 1
	c.wash(0, y, c.w(), 1, p.SurfaceHi)
	at := c.spans(2, y, c.w()/3, state...)
	keysW := 0
	from := len(hs)
	for i, h := range hs {
		w := width(h.Key) + width(h.Label) + 3
		if keysW+w > c.w()-at-4 {
			from = i
			break
		}
		keysW += w
	}
	kx := c.w() - keysW
	if n := spansWidth(context); at+n+6 < kx {
		c.spans(at+3, y, n, context...)
	}
	for _, h := range hs[:from] {
		fg := p.Text
		if !c.isOn() {
			fg = p.Muted
		}
		kx = c.text(kx, y, h.Key, fg) + 1
		kx = c.text(kx, y, h.Label, p.TextDim) + 2
	}
	return c.sub(2, 3, c.w()-4, c.h()-5)
}

// button draws a dialog choice; the focused one is filled.
func button(c canvas, x, y int, label string, focused, danger bool, p render.Palette) int {
	fg, bg := p.TextDim, p.SurfaceHi
	if danger {
		fg = p.Rose
	}
	if focused {
		fg, bg = p.Text, p.FocusBg
	}
	c.wash(x, y, width(label)+4, 1, bg)
	if focused {
		c.cell(x, y, '▸', p.Focus, 0)
	}
	c.put(x+2, y, width(label), label, fg, boldIf(focused))
	return x + width(label) + 6
}

// bigDigits draws a figure three rows tall, the largest text on a screen.
func bigDigits(c canvas, x, y int, s string, fg vt.Color) int {
	shapes := map[rune][3]string{
		'0': {"█▀█", "█ █", "▀▀▀"}, '1': {"▀█ ", " █ ", "▀▀▀"}, '2': {"▀▀█", "█▀▀", "▀▀▀"}, '3': {"▀▀█", " ▀█", "▀▀▀"},
		'4': {"█ █", "▀▀█", "  ▀"}, '5': {"█▀▀", "▀▀█", "▀▀▀"}, '6': {"█▀▀", "█▀█", "▀▀▀"}, '7': {"▀▀█", "  █", "  ▀"},
		'8': {"█▀█", "█▀█", "▀▀▀"}, '9': {"█▀█", "▀▀█", "▀▀▀"}, '.': {" ", " ", "▀"}, '$': {"$", " ", " "},
	}
	for _, r := range s {
		g := shapes[r]
		for i, part := range g {
			c.text(x, y+i, part, fg)
		}
		x += width(g[0]) + 1
	}
	return x
}

// blank is a designed empty state: what would be here, and what to do next.
func blank(c canvas, title, next string, p render.Palette) {
	y := max(c.h()/3, 0)
	c.center(y, bo(title, p.Text))
	c.center(y+2, tx(next, p.TextDim))
}
