package queues

import (
	"slices"

	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"
)

// target is what the cursor can stand on: a record, or something to do.
type target struct{ Kind, ID string }

const (
	onEntry = "queue_entry"
	onRun   = "run"
	onStep  = "step" // id is the run, a slash and the number of the step
	onMade  = "made" // id is the noun, a slash and the ID
	onDo    = "do"   // id is a command of the page
	onKey   = "key"  // id is the ID of the binding
	onQueue = "queue"
	onText  = "text" // id is the number of the line
)

// cell is a text at its place in a line.
type cell struct {
	x, w  int
	text  string
	ink   string
	bold  bool
	right bool // the text ends where the cell ends
}

// spot is a part of a line that the cursor, or a click, can stand on. Side 1 is the right one of
// two columns, and a whole line has side 0.
type spot struct {
	x, w int
	to   target
	side int
	only bool // for a click only
}

// line is one line of the page. Everything on the page is made of them, so all of it scrolls,
// moves and lines up the same way.
type line struct {
	Cells []cell
	Spots []spot
	Rule  bool
}

func text(x, w int, s, ink string) line { return line{Cells: []cell{{x: x, w: w, text: s, ink: ink}}} }

func (l line) on(x, w int, to target) line {
	l.Spots = append(slices.Clone(l.Spots), spot{x: x, w: w, to: to})
	return l
}

// heading is a title with a remark behind it.
func heading(x, w int, title, ink string, more ...string) line {
	at := x + render.StringWidth(title) + 2
	l := line{Cells: []cell{{x: x, w: w, text: title, ink: ink, bold: true}}}
	for _, m := range more {
		if m == "" || at >= x+w {
			continue
		}
		l.Cells = append(l.Cells, cell{x: at, w: x + w - at, text: m, ink: "muted"})
		at += render.StringWidth(m) + 2
	}
	return l
}

// row puts texts under the heads of columns.
func row(cols list.Columns, cells map[string]cell) line {
	var l line
	for _, col := range cols {
		if c, ok := cells[col.ID]; ok && c.text != "" {
			c.x, c.w, c.right = col.X, col.W, col.Right
			l.Cells = append(l.Cells, c)
		}
	}
	return l
}

// beside puts two blocks next to each other, with a line between them at x.
func beside(left, right []line, x int) []line {
	n := max(len(left), len(right))
	out := make([]line, n)
	for i := range n {
		out[i].Cells = append(out[i].Cells, cell{x: x, w: 1, text: "│", ink: "border"})
		if i < len(left) {
			out[i].Cells = append(out[i].Cells, left[i].Cells...)
			out[i].Spots = append(out[i].Spots, left[i].Spots...)
		}
		if i < len(right) {
			out[i].Cells = append(out[i].Cells, right[i].Cells...)
			for _, s := range right[i].Spots {
				s.side = 1
				out[i].Spots = append(out[i].Spots, s)
			}
		}
	}
	return out
}

// widest is the widest of the texts, but at most so wide.
func widest(most int, texts ...string) int {
	w := 0
	for _, t := range texts {
		w = max(w, render.StringWidth(t))
	}
	return min(w, most)
}

func color(pal render.Palette, ink string) vt.Color {
	switch ink {
	case "", "text":
		return pal.Text
	case "border":
		return pal.Border
	}
	return pal.SemanticColor(ink)
}

// sheet is the lines of a view and the cursor in them. j and k go down and up on the side of the
// cursor, as it looks on the screen.
type sheet struct {
	lines  []line
	scroll list.List // its cursor is a line, not a stop
	at     target
	side   int
}

// stop is a place where the cursor can stand: a line, and the spot in it.
type stop struct {
	line int
	spot spot
}

func (h *sheet) stops() []stop {
	var out []stop
	two := 0
	for i, l := range h.lines {
		var here []spot
		for _, s := range l.Spots {
			if !s.only {
				here = append(here, s)
				two = max(two, s.side)
			}
		}
		if len(here) == 0 {
			continue
		}
		pick := here[0]
		if k := slices.IndexFunc(here, func(s spot) bool { return s.side == h.side }); k >= 0 {
			pick = here[k]
		} else if h.beside(i) {
			continue // the other column: the cursor goes past it
		}
		out = append(out, stop{i, pick})
	}
	return out
}

// beside is true for a line in the part of the page that has two columns.
func (h *sheet) beside(i int) bool {
	return slices.ContainsFunc(h.lines[i].Cells, func(c cell) bool { return c.text == "│" && c.ink == "border" })
}

func (h *sheet) index(stops []stop) int {
	return max(0, slices.IndexFunc(stops, func(s stop) bool { return s.spot.to == h.at }))
}

// set takes new lines. The cursor stays on what it was on, or else at the same place.
func (h *sheet) set(lines []line, first func(target) bool) {
	was := h.index(h.stops())
	h.lines = lines
	if h.find(h.at) {
		return
	}
	stops := h.stops()
	if len(stops) == 0 {
		return
	}
	if h.at == (target{}) && first != nil {
		for _, l := range lines {
			for _, s := range l.Spots {
				if !s.only && first(s.to) {
					h.find(s.to)
					return
				}
			}
		}
	}
	h.at = stops[min(was, len(stops)-1)].spot.to
}

// find puts the cursor on something, on whichever side it is.
func (h *sheet) find(to target) bool {
	for i, l := range h.lines {
		for _, s := range l.Spots {
			if s.to == to && !s.only && to != (target{}) {
				h.at = to
				if h.beside(i) {
					h.side = s.side
				}
				return true
			}
		}
	}
	return false
}

func (h *sheet) pick(i int) {
	if stops := h.stops(); len(stops) > 0 {
		h.at = stops[max(0, min(i, len(stops)-1))].spot.to
	}
}

// aside goes to the other column, to what is nearest there.
func (h *sheet) aside(side int) {
	stops := h.stops()
	if side < 0 || side > 1 || side == h.side || len(stops) == 0 {
		return
	}
	from := stops[h.index(stops)].line
	best, far := target{}, len(h.lines)+1
	for i, l := range h.lines {
		for _, s := range l.Spots {
			if d := max(i-from, from-i); s.side == side && !s.only && h.beside(i) && h.beside(from) && d < far {
				best, far = s.to, d
			}
		}
	}
	if best != (target{}) {
		h.side, h.at = side, best
	}
}

// settle keeps the cursor in sight. From the first stop, the top of the page is in sight too.
func (h *sheet) settle(rows int) {
	stops := h.stops()
	at := 0
	if len(stops) > 0 {
		i := h.index(stops)
		if at = stops[i].line; i == 0 && at < rows {
			at = 0
		}
	}
	h.scroll.Select(at, len(h.lines))
	h.scroll.Settle(len(h.lines), rows)
}

// on is what the cursor stands on.
func (h *sheet) on() target  { return h.at }
func (h *sheet) column() int { return h.side }

// move puts the cursor on something that the next lines have, or on their first stop.
func (h *sheet) move(to target, side int) { h.at, h.side = to, side }

func (h *sheet) off(n int) { h.scroll.SetScrolloff(n) }

// cursor is the place of the cursor among the stops, and the first and last stop in sight.
func (h *sheet) cursor() page.Cursor {
	stops := h.stops()
	c := page.Cursor{At: h.index(stops), Size: len(stops), Chrome: 4, RowHeight: 1, HasViewport: true}
	top, bottom := h.scroll.ViewRange(len(h.lines))
	c.ViewTop = -1
	for i, s := range stops {
		if s.line >= top && s.line <= bottom {
			if c.ViewTop < 0 {
				c.ViewTop = i
			}
			c.ViewBottom = i
		}
	}
	c.ViewTop = max(0, c.ViewTop)
	return c
}

func (h *sheet) draw(c page.Canvas, area render.Rect) {
	top := h.scroll.Top()
	shown := min(area.H, len(h.lines)-top)
	stops := h.stops()
	mark := stop{line: -1}
	if len(stops) > 0 {
		mark = stops[h.index(stops)]
	}
	for i := range max(0, shown) {
		drawLine(c, area.X, area.Y+i, area.W, h.lines[top+i], top+i == mark.line, mark.spot)
	}
	c.Screen.DrawScrollBadge(area.X+area.W-2, area.Y+area.H, top, shown, len(h.lines), c.Palette, c.Palette.Bg)
}

func drawLine(c page.Canvas, x0, y, w int, l line, focused bool, on spot) {
	pal, scr := c.Palette, c.Screen
	if l.Rule {
		scr.DrawHLine(x0+margin, y, w-2*margin, pal.Border, pal.Bg)
		return
	}
	if focused {
		back := pal.Surface
		if c.Live {
			back = pal.FocusBg
			scr.SetCell(x0+on.x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: back, Width: 1})
		}
		scr.FillRect(render.Rect{X: x0 + on.x, Y: y, W: on.w, H: 1}, ' ', pal.Text, back, 0)
	}
	for _, t := range l.Cells {
		bg, attr := pal.Bg, vt.Attr(0)
		if focused && t.x >= on.x && t.x < on.x+on.w {
			if bg = pal.Surface; c.Live {
				bg = pal.FocusBg
			}
		}
		if t.bold {
			attr = vt.AttrBold
		}
		width := min(t.w, w-t.x-1)
		if width <= 0 {
			continue
		}
		x := t.x
		if t.right {
			x += max(0, width-render.StringWidth(t.text))
		}
		scr.DrawTruncated(x0+x, y, t.x+width-x, t.text, color(pal, t.ink), bg, attr)
	}
	for _, s := range l.Spots {
		scr.AddHit(render.HitZone{Rect: render.Rect{X: x0 + s.x - 1, Y: y, W: s.w + 1, H: 1}, Scope: "page", Kind: s.to.Kind, ID: s.to.ID, Index: -1})
	}
}
