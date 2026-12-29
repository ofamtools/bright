package view

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Line is one screen line of a bound view, for a place that lays the lines out itself,
// such as a card that scrolls line by line.
type Line struct {
	name  string
	text  string
	color string
	attrs vt.Attr
	part  *textLine // a line of a text
	row   *row      // a line of values, or a rule
}

// Lines is the whole view as lines of w columns: the head, then the spots.
func (b Bound) Lines(w int) []Line {
	var out []Line
	if b.problem != "" {
		out = append(out, Line{text: "! " + b.problem + " · showing " + b.view, color: "rose", attrs: vt.AttrBold})
	}
	for _, rows := range [][]row{b.head, b.rows} {
		for i := range rows {
			out = append(out, rows[i].asLines(w)...)
		}
	}
	return out
}

// asLines is the row as screen lines of w columns. A dot strip has none.
func (r *row) asLines(w int) []Line {
	switch r.kind {
	case "dots":
		return nil
	case "markdown":
		var out []Line
		for _, l := range r.wrapped(w) {
			out = append(out, Line{name: r.name, text: l.text, color: r.color, attrs: r.attrs, part: &l})
		}
		return out
	case "rule":
		return []Line{{name: r.name, text: strings.Repeat("─", max(0, w)), color: "border", row: r}}
	}
	if r.empty() {
		return nil
	}
	texts := make([]string, 0, len(r.cells))
	for _, c := range r.cells {
		texts = append(texts, c.said())
	}
	return []Line{{name: r.name, text: strings.Join(texts, " "), row: r}}
}

func (c cell) said() string { return c.text }

// Name is the name of the node that the line comes from.
func (l Line) Name() string { return l.name }

// Text is what the line says, without colours.
func (l Line) Text() string { return l.text }

// Look is the colour and the attributes of the line's plain text.
func (l Line) Look(pal render.Palette) (vt.Color, vt.Attr) {
	fg, attrs := paint(pal, l.color), l.attrs
	if l.part != nil {
		if l.part.tone != "" {
			fg = paint(pal, l.part.tone)
		}
		if l.part.bold {
			attrs |= vt.AttrBold
		}
	}
	return fg, attrs
}

// Draw paints the line at x, y in w columns.
func (l Line) Draw(scr *render.Screen, x, y, w int, bg vt.Color, pal render.Palette) {
	fg, attrs := l.Look(pal)
	switch {
	case l.part != nil:
		drawLine(*l.part, scr, x, y, w, fg, bg, attrs, pal)
	case l.row != nil:
		l.row.draw(Frame{Screen: scr, Palette: pal}, x, y, x+w, y+1, bg)
	default:
		scr.DrawTruncated(x, y, w, l.text, fg, bg, attrs)
	}
}
