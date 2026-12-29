package grid

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Look is a table on the screen: where it is, which columns are in view and what has the focus.
type Look struct {
	X, W    int // the whole row, with its star gutter
	View    View
	Row     int // the focused one
	Col     int
	Scope   string
	Focused bool // the keys go to the table
}

// Gutter is the cells before the first column: the mark of the focus and the star.
const Gutter = 1 + render.StarGutterWidth

// Head is how a column is named above the table.
type Head struct {
	Text string
	FG   vt.Color
}

// Header draws the names of the columns.
func (l Look) Header(c page.Canvas, y int, head func(col int) Head) {
	pal := c.Palette
	c.Screen.FillRect(render.Rect{X: l.X, Y: y, W: l.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	x := l.X + Gutter
	for i, col := range l.View.Cols {
		w := max(1, l.View.Widths[i]-1)
		h := head(col)
		fg, bg, attr := h.FG, pal.Surface, vt.AttrBold
		if l.Focused && col == l.Col && l.Scope != Row {
			fg, bg = pal.Bg, pal.Focus
			if l.Scope == Cell {
				fg, bg, attr = pal.Focus, pal.FocusBg, attr|vt.AttrUnderline
			}
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', fg, bg, attr)
		}
		c.Screen.DrawTruncated(x, y, w, h.Text, fg, bg, attr)
		x += l.View.Widths[i]
	}
}

// Value is what is in a cell. Before and Mark are drawn in front of the text, as the lines and
// the fold sign of a tree.
type Value struct {
	Text         string
	FG           vt.Color
	Attrs        vt.Attr
	Column       string // the name of the column, for clicks
	Before, Mark string
	MarkFG       vt.Color
}

// Line is one row of the table.
type Line struct {
	Index   int
	ID      string
	Starred bool
}

// Line draws a row.
func (l Look) Line(c page.Canvas, y int, row Line, value func(col int) Value) {
	pal := c.Palette
	here := row.Index == l.Row
	bg := pal.Bg
	switch {
	case here && l.Focused && l.Scope == Row:
		bg = pal.FocusBg
	case here:
		bg = pal.SurfaceHi
	case row.Index%2 == 1:
		bg = pal.Surface
	}
	all := render.Rect{X: l.X, Y: y, W: l.W, H: 1}
	c.Screen.FillRect(all, ' ', pal.Text, bg, 0)
	if here && l.Focused {
		c.Screen.SetCell(l.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	c.Screen.DrawStarGutter(l.X+1, y, row.Starred, bg, pal)
	c.Screen.AddHit(render.HitZone{Rect: all, Scope: "page", Kind: "row", ID: row.ID, Index: row.Index, Sub: -1})
	x := l.X + Gutter
	for i, col := range l.View.Cols {
		at := render.Rect{X: x, Y: y, W: max(1, l.View.Widths[i]-1), H: 1}
		v := value(col)
		l.cell(c, at, bg, v, here, col)
		c.Screen.AddHit(render.HitZone{Rect: at, Scope: "page", Kind: "cell", ID: v.Column, Index: row.Index, Sub: col})
		x += l.View.Widths[i]
	}
}

func (l Look) cell(c page.Canvas, at render.Rect, rowBG vt.Color, v Value, here bool, col int) {
	pal, bg := c.Palette, rowBG
	inCol := l.Focused && col == l.Col
	focused := inCol && here && l.Scope != Row
	if focused || inCol && l.Scope == Column {
		bg = pal.FocusBg
		c.Screen.FillRect(at, ' ', pal.Text, bg, 0)
	}
	if focused {
		if at.X > l.X+Gutter {
			c.Screen.SetCell(at.X-1, at.Y, vt.Cell{Rune: '▏', FG: pal.Focus, BG: rowBG, Width: 1})
		}
		v.Attrs |= vt.AttrBold | vt.AttrUnderline
		if v.Text == "" {
			v.Text, v.FG = "—", pal.Focus
		}
	}
	x, end := at.X, at.X+at.W
	if v.Before != "" {
		x = c.Screen.DrawTruncated(x, at.Y, end-x, v.Before, pal.Muted, bg, 0)
	}
	if v.Mark != "" && end-x > 2 {
		x = c.Screen.DrawText(x, at.Y, 2, v.Mark, v.MarkFG, bg, vt.AttrBold)
	}
	if end > x {
		c.Screen.DrawTruncated(x, at.Y, end-x, v.Text, v.FG, bg, v.Attrs)
	}
}
