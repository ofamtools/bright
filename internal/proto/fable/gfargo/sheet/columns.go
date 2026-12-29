// Package sheet draws aligned rows: columns that drop by priority when the
// width runs out, cells that truncate, and the address line above them.
package sheet

import (
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

const gutter = 2

// Col is one column. W is its fixed width; W 0 means it takes the rest of the
// row; other columns drop to keep it at Min or more. Drop says which column goes first when the row
// is too narrow: the highest number goes first, 0 never goes.
type Col struct {
	Title string
	W     int
	Min   int
	Right bool
	Drop  int
}

// Cell is the text of one column in one row. Mark is the rune range of a
// filter match; it is underlined.
type Cell struct {
	Text string
	FG   vt.Color
	Bold bool
	Mark [2]int
}

// Layout is the columns that fit a width, with their places.
type Layout struct {
	cols []Col
	x, w []int
}

func need(c Col) int {
	if c.W > 0 {
		return c.W
	}
	return c.Min
}

// Fit chooses the columns that fit into width and places them from x 1 on.
func Fit(cols []Col, width int) Layout {
	show := make([]bool, len(cols))
	for i := range show {
		show[i] = true
	}
	room := width - 2
	for {
		total, n, worst := 0, 0, -1
		for i, c := range cols {
			if !show[i] {
				continue
			}
			total += need(c)
			n++
			if c.Drop > 0 && (worst < 0 || c.Drop > cols[worst].Drop) {
				worst = i
			}
		}
		total += gutter * max(n-1, 0)
		if total <= room || worst < 0 {
			l := Layout{cols: cols, x: make([]int, len(cols)), w: make([]int, len(cols))}
			x := 1
			for i, c := range cols {
				if !show[i] {
					continue
				}
				l.w[i] = need(c)
				if c.W == 0 {
					// The last resort when nothing is left to drop: the open column shrinks.
					l.w[i] = max(l.w[i]+room-total, 4)
				}
				l.x[i] = x
				x += l.w[i] + gutter
			}
			return l
		}
		show[worst] = false
	}
}

// Shows reports whether column i fits.
func (l Layout) Shows(i int) bool { return l.w[i] > 0 }

// Head draws the column titles on row y, with an arrow on the sorted column.
func (l Layout) Head(p kit.Pen, y, sorted int, down bool) {
	for i, c := range l.cols {
		title := c.Title
		if i == sorted {
			if down {
				title += " ▾"
			} else {
				title += " ▴"
			}
		}
		l.cell(p, y, i, Cell{Text: title, FG: p.Pal().Muted})
	}
}

// Row draws one row of cells on row y.
func (l Layout) Row(p kit.Pen, y int, cells []Cell) {
	for i := range min(len(cells), len(l.cols)) {
		l.cell(p, y, i, cells[i])
	}
}

func (l Layout) cell(p kit.Pen, y, i int, c Cell) {
	w := l.w[i]
	if w <= 0 || c.Text == "" {
		return
	}
	var attr vt.Attr
	if c.Bold {
		attr = vt.AttrBold
	}
	text := []rune(kit.Cut(c.Text, w))
	x := l.x[i]
	if l.cols[i].Right {
		x += w - kit.Width(string(text))
	}
	from, to := kit.Clamp(c.Mark[0], 0, len(text)), kit.Clamp(c.Mark[1], 0, len(text))
	if to <= from {
		p.Attr(x, y, string(text), c.FG, attr)
		return
	}
	x = p.Attr(x, y, string(text[:from]), c.FG, attr)
	x = p.Attr(x, y, string(text[from:to]), p.Pal().Accent, attr|vt.AttrUnderline)
	p.Attr(x, y, string(text[to:]), c.FG, attr)
}

// Address draws where the user is on row 0: the path of the drill-down, the
// last part in bold, and a short note flush right.
func Address(p kit.Pen, note Cell, parts ...string) {
	c := p.Pal()
	noteW := kit.Width(note.Text)
	left := p.Sub(1, 0, p.W()-noteW-4, 1)
	x := 0
	for i, part := range parts {
		if i > 0 {
			x = left.Put(x, 0, " / ", c.Muted)
		}
		if i == len(parts)-1 {
			x = left.Bold(x, 0, part, c.Text)
		} else {
			x = left.Put(x, 0, part, c.TextDim)
		}
	}
	if noteW > 0 && noteW < p.W()-2 {
		var attr vt.Attr
		if note.Bold {
			attr = vt.AttrBold
		}
		p.Attr(p.W()-1-noteW, 0, note.Text, note.FG, attr)
	}
}

// Field draws "label  value" on row y with the values on one edge.
func Field(p kit.Pen, y, labelW int, label, value string, fg vt.Color) {
	p.Cell(1, y, labelW, label, p.Pal().Muted)
	p.Put(labelW+3, y, value, fg)
}
