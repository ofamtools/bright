package editor

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/structdoc"
	"ofam.dev/o-term/vt"
)

func (t *treeLens) where() string {
	n := t.node()
	if n == nil {
		return ""
	}
	what := fmt.Sprintf("%s · %s", n.Path(), n.Kind())
	if n.Holds() {
		return fmt.Sprintf("%s · %d inside", what, len(n.Children()))
	}
	return what + " · " + grid.OneLine(t.json().Value(n))
}

func (t *treeLens) hint() string {
	return "enter edit/fold · o new · a inside · x take out · p put · R key · C JSON · J/K move · f path · y value · Y path · u undo · ctrl+s save · tab table"
}

func (t *sheetLens) where() string {
	s, row := t.sheet(), t.row()
	if s == nil || row < 0 || len(s.columns()) == 0 {
		return ""
	}
	return fmt.Sprintf("%s · row %d of %d · %s · %s", grid.ScopeLabel(t.scope), row+1, s.size(), s.columns()[t.col], grid.OneLine(s.cell(row, t.col)))
}

func (t *sheetLens) hint() string {
	return "enter edit · o row · A column · x take out · p put · J/K move · </> column · R name · ~ sort · m scope · y copy · u undo · ctrl+s save · tab text"
}

func (t *headLens) where() string {
	i := t.section()
	if i < 0 {
		return ""
	}
	return fmt.Sprintf("line %d · %s", t.sections()[i].Line()+1, t.sections()[i].Title())
}

func (t *headLens) hint() string {
	return "enter go there · J/K move section · </> level · y copy · u undo · ctrl+s save · tab preview"
}

func (t *treeLens) draw(c page.Canvas, r render.Rect, search string) {
	pal := c.Palette
	if len(t.shown) == 0 {
		text := "The file is empty. Press tab until you see [text], and type"
		if search != "" {
			text = "Nothing matches " + search
		}
		c.Screen.DrawTruncated(r.X+2, r.Y, r.W-4, text, pal.Muted, pal.Bg, 0)
		return
	}
	at := t.rows.At(len(t.shown))
	look := grid.Look{X: r.X, W: r.W, View: grid.View{Cols: []int{0}, Widths: []int{r.W - grid.Gutter}}, Row: at, Scope: grid.Row, Focused: c.Live}
	for y, i := r.Y, t.rows.Top(); i < len(t.shown) && y < r.Y+r.H; y, i = y+1, i+1 {
		n := t.shown[i]
		look.Line(c, y, grid.Line{Index: i, ID: n.Path()}, func(int) grid.Value { return t.nodeValue(n, pal) })
		t.drawNodeValue(c, y, r, n, i == at)
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y-1, t.rows.Top(), min(r.H, len(t.shown)-t.rows.Top()), len(t.shown), pal, pal.Bg)
}

// nodeValue is the key of a value, or its place in the array.
func (t *treeLens) nodeValue(n *structdoc.Node, pal render.Palette) grid.Value {
	v := grid.Value{Before: strings.Repeat("  ", t.depth[n]), Mark: "· ", MarkFG: pal.Muted, FG: pal.Blue, Text: n.Key()}
	if n.Holds() {
		v.Mark, v.MarkFG = "▾ ", pal.Cyan
		if t.isClosed(n) {
			v.Mark, v.MarkFG = "▸ ", pal.Amber
		}
	}
	if !n.Keyed() {
		v.FG, v.Text = pal.Muted, fmt.Sprint(n.Index())
		if n.Parent() == nil {
			v.Text = "$"
		}
	}
	return v
}

const keyWidth = 40

// drawNodeValue draws the value behind the key, at the same place in all rows.
func (t *treeLens) drawNodeValue(c page.Canvas, y int, r render.Rect, n *structdoc.Node, here bool) {
	pal := c.Palette
	x := r.X + grid.Gutter + min(keyWidth, r.W/2)
	bg := c.Screen.CellAt(r.X+r.W-1, y).BG
	fg := map[structdoc.Kind]vt.Color{
		structdoc.String: pal.Emerald, structdoc.Number: pal.Amber, structdoc.Bool: pal.Violet, structdoc.Null: pal.Muted,
	}[n.Kind()]
	text := ""
	if n.Holds() {
		fg, text = pal.Muted, fmt.Sprintf("%d in %s", len(n.Children()), map[structdoc.Kind]string{structdoc.Object: "{}", structdoc.Array: "[]"}[n.Kind()])
	} else if text = grid.OneLine(t.json().Value(n)); text == "" {
		fg, text = pal.Muted, "(empty)"
	}
	var attrs vt.Attr
	if here {
		attrs = vt.AttrBold
	}
	c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: r.X + r.W - x + 1, H: 1}, ' ', fg, bg, 0)
	c.Screen.DrawTruncated(x, y, r.X+r.W-x-1, text, fg, bg, attrs)
}

func (t *sheetLens) draw(c page.Canvas, r render.Rect, search string) {
	pal := c.Palette
	s := t.sheet()
	if s == nil || len(s.columns()) == 0 {
		c.Screen.DrawTruncated(r.X+2, r.Y, r.W-4, "There is no column yet. A makes one", pal.Muted, pal.Bg, 0)
		return
	}
	cols := s.columns()
	look := grid.Look{
		X: r.X, W: r.W, View: grid.Visible(t.widthsOf(s), r.W-grid.Gutter, t.first),
		Row: t.rows.At(len(t.shown)), Col: t.col, Scope: t.scope, Focused: c.Live,
	}
	look.Header(c, r.Y, func(col int) grid.Head {
		h := grid.Head{Text: cols[col], FG: pal.Blue}
		if t.wide[cols[col]] {
			h.FG = pal.Amber
		}
		return h
	})
	if len(t.shown) == 0 {
		text := "No rows yet. o makes one"
		if search != "" {
			text = "Nothing matches " + search
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+1, r.W-4, text, pal.Muted, pal.Bg, 0)
		return
	}
	for y, i := r.Y+1, t.rows.Top(); i < len(t.shown) && y < r.Y+r.H; y, i = y+1, i+1 {
		look.Line(c, y, grid.Line{Index: i, ID: fmt.Sprint(t.shown[i])}, func(col int) grid.Value {
			return grid.Value{Text: grid.OneLine(s.cell(t.shown[i], col)), FG: pal.Text, Column: cols[col]}
		})
	}
	more := ""
	if look.View.Left {
		more += "◀ "
	}
	if look.View.Right {
		more += "▶"
	}
	c.Screen.DrawText(r.X+1, r.Y-1, r.W-2, fmt.Sprintf("%d rows · column %d of %d %s", len(t.shown), t.col+1, len(cols), more), pal.Muted, pal.Bg, 0)
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y-1, t.rows.Top(), min(r.H-1, len(t.shown)-t.rows.Top()), len(t.shown), pal, pal.Bg)
}

func (t *headLens) draw(c page.Canvas, r render.Rect, search string) {
	pal := c.Palette
	if len(t.shown) == 0 {
		c.Screen.DrawTruncated(r.X+2, r.Y, r.W-4, "No headings here", pal.Muted, pal.Bg, 0)
		return
	}
	look := grid.Look{
		X: r.X, W: r.W, View: grid.View{Cols: []int{0}, Widths: []int{r.W - grid.Gutter}},
		Row: t.rows.At(len(t.shown)), Scope: grid.Row, Focused: c.Live,
	}
	for y, i := r.Y, t.rows.Top(); i < len(t.shown) && y < r.Y+r.H; y, i = y+1, i+1 {
		s := t.sections()[t.shown[i]]
		look.Line(c, y, grid.Line{Index: i, ID: fmt.Sprint(s.Line())}, func(int) grid.Value {
			v := grid.Value{Before: strings.Repeat("  ", s.Level()-1), Mark: "# ", MarkFG: pal.Muted, Text: s.Title(), FG: pal.Text}
			if s.Level() == 1 {
				v.FG, v.Attrs = pal.Cyan, vt.AttrBold
			}
			return v
		})
	}
}
