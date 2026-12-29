package ui

import (
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

// Col is one column of a table. Every row draws through the same slots, so
// each field keeps one left edge down the screen.
type Col struct {
	Title string
	W     int  // cells; 0 takes what is left
	Right bool // numbers align right
	Drop  int  // left out when the table is narrower than this
}

// Slot is where a column landed.
type Slot struct{ Col, X, W int }

const gutter = 2

// Fit places the columns that have room in w cells.
func Fit(cols []Col, w int) []Slot {
	fixed, flex := 0, -1
	var keep []int
	for i, c := range cols {
		if c.Drop > w {
			continue
		}
		keep = append(keep, i)
		if c.W == 0 {
			flex = i
		}
		fixed += c.W
	}
	rest := max(w-fixed-gutter*(len(keep)-1), 6)
	out := make([]Slot, 0, len(keep))
	x := 0
	for _, i := range keep {
		cw := cols[i].W
		if i == flex {
			cw = rest
		}
		out = append(out, Slot{Col: i, X: x, W: cw})
		x += cw + gutter
	}
	return out
}

// Head draws the column titles. The sorted column carries its direction mark
// and an underline. numbered leads each title with the digit that sorts it; on
// the sorted column the mark takes the digit's place, so no column changes width.
func Head(p kit.Pen, y int, cols []Col, slots []Slot, sorted int, mark string, numbered bool) {
	c := p.Pal()
	for _, s := range slots {
		title, fg, attr := cols[s.Col].Title, c.TextDim, vt.AttrBold
		lead, leadInk := "", c.Muted
		if numbered {
			lead = string(rune('1'+s.Col)) + " "
		}
		if s.Col == sorted {
			fg, attr = c.Text, vt.AttrBold|vt.AttrUnderline
			if numbered {
				lead, leadInk = mark+" ", c.Text
			} else {
				title += " " + mark
			}
		}
		title = kit.Cut(title, s.W-kit.Width(lead))
		x := s.X
		if cols[s.Col].Right {
			x += s.W - kit.Width(lead) - kit.Width(title)
		}
		x = p.Put(x, y, lead, leadInk)
		p.Sub(x, y, s.X+s.W-x, 1).Attr(0, 0, title, fg, attr)
	}
}

// Field draws one value in its slot.
func Field(p kit.Pen, y int, cols []Col, s Slot, text string, fg vt.Color) {
	if cols[s.Col].Right {
		p.Right(s.X, y, s.W, text, fg)
		return
	}
	p.Cell(s.X, y, s.W, text, fg)
}
