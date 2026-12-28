package queues

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/tui/value"
)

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

type cell struct {
	x, w        int
	text, ink   string
	bold, right bool
}

type spot struct {
	x, w, side int
	to         target
	only       bool
}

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

func heading(x, w int, title, ink string, more ...string) line {
	at := x + render.StringWidth(title) + 2
	l := line{Cells: []cell{{x: x, w: w, text: title, ink: ink, bold: true}}}
	for _, m := range more {
		if m != "" && at < x+w {
			l.Cells = append(l.Cells, cell{x: at, w: x + w - at, text: m, ink: "muted"})
			at += render.StringWidth(m) + 2
		}
	}
	return l
}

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

func beside(left, right []line, x int) []line {
	out := make([]line, max(len(left), len(right)))
	for i := range out {
		out[i].Cells = append(out[i].Cells, cell{x: x, w: 1, text: "│", ink: "border"})
		if i < len(left) {
			out[i].Cells, out[i].Spots = append(out[i].Cells, left[i].Cells...), append(out[i].Spots, left[i].Spots...)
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

func widest(most int, texts ...string) int {
	w := 0
	for _, t := range texts {
		w = max(w, render.StringWidth(t))
	}
	return min(w, most)
}

type sheet struct {
	lines       []line
	at          target
	side        int
	top, bottom int
}

type stop struct {
	line int
	spot spot
}

func (h *sheet) stops() []stop {
	var out []stop
	for i, l := range h.lines {
		var here []spot
		for _, s := range l.Spots {
			if !s.only {
				here = append(here, s)
			}
		}
		if len(here) == 0 {
			continue
		}
		pick := here[0]
		if k := slices.IndexFunc(here, func(s spot) bool { return s.side == h.side }); k >= 0 {
			pick = here[k]
		} else if h.beside(i) {
			continue
		}
		out = append(out, stop{i, pick})
	}
	return out
}

func (h *sheet) beside(i int) bool {
	return slices.ContainsFunc(h.lines[i].Cells, func(c cell) bool { return c.text == "│" && c.ink == "border" })
}

func (h *sheet) index(stops []stop) int {
	return max(0, slices.IndexFunc(stops, func(s stop) bool { return s.spot.to == h.at }))
}

func (h *sheet) mark() stop {
	if stops := h.stops(); len(stops) > 0 {
		return stops[h.index(stops)]
	}
	return stop{line: -1}
}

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

func (h *sheet) focusLine(rows int) int {
	stops := h.stops()
	if len(stops) == 0 {
		return 0
	}
	i := h.index(stops)
	if at := stops[i].line; i == 0 && at < rows {
		return 0
	} else {
		return at
	}
}

func (h *sheet) on() target               { return h.at }
func (h *sheet) column() int              { return h.side }
func (h *sheet) move(to target, side int) { h.at, h.side = to, side }
func (h *sheet) setView(top, bottom int)  { h.top, h.bottom = top, bottom }

func (h *sheet) cursor() page.Cursor {
	stops := h.stops()
	c := page.Cursor{At: h.index(stops), Size: len(stops), Chrome: 4, RowHeight: 1, HasViewport: true, ViewTop: -1}
	for i, s := range stops {
		if s.line >= h.top && s.line <= h.bottom {
			if c.ViewTop < 0 {
				c.ViewTop = i
			}
			c.ViewBottom = i
		}
	}
	c.ViewTop = max(0, c.ViewTop)
	return c
}

func (h *sheet) declLines(width func() int) []declarative.Line {
	out := make([]declarative.Line, len(h.lines))
	for i := range h.lines {
		idx := i
		out[i] = declarative.Line{
			Key:    strconv.Itoa(i),
			Values: func() []value.Field { return lineFields(h.lines[idx], idx, width(), h.mark()) },
		}
	}
	return out
}

type placedCell struct {
	x, end    int
	text, ink string
	bold      bool
}

func fitCell(text string, maxW int) string {
	if maxW <= 0 || runewidth.StringWidth(text) <= maxW {
		return text
	}
	if maxW == 1 {
		return "…"
	}
	return runewidth.Truncate(text, maxW, "…")
}

func placedCells(cells []cell, totalW int) []placedCell {
	out := make([]placedCell, 0, len(cells))
	for _, t := range cells {
		width := min(t.w, totalW-t.x-1)
		if width <= 0 || t.text == "" {
			continue
		}
		x := t.x
		if t.right {
			x += max(0, width-render.StringWidth(t.text))
		}
		if s := fitCell(t.text, t.x+width-x); s != "" {
			out = append(out, placedCell{x, x + render.StringWidth(s), s, cmp.Or(t.ink, "text"), t.bold})
		}
	}
	slices.SortStableFunc(out, func(a, b placedCell) int { return cmp.Compare(a.x, b.x) })
	return out
}

func sliceWords(cells []placedCell, fromX, toX int, padToEnd bool) []declarative.Word {
	if toX <= fromX {
		return nil
	}
	var out []declarative.Word
	cur := fromX
	for _, c := range cells {
		if c.end <= fromX || c.x >= toX {
			continue
		}
		if x := max(cur, c.x); x > cur {
			out, cur = append(out, declarative.Word{Text: strings.Repeat(" ", x-cur), Tone: "text", Cut: true}), x
		}
		if cur >= toX {
			break
		}
		txt := c.text
		for seen, i := 0, 0; c.x < cur && i < len(txt); {
			r, sz := rune(txt[i]), 1
			if r >= 0x80 {
				runes := []rune(txt[i:])
				r, sz = runes[0], len(string(r))
			}
			if seen >= cur-c.x {
				txt = txt[i:]
				break
			}
			seen, i = seen+runewidth.RuneWidth(r), i+sz
		}
		if txt = fitCell(txt, toX-cur); txt != "" {
			out, cur = append(out, declarative.Word{Text: txt, Tone: c.ink, Bold: c.bold, Cut: true}), cur+render.StringWidth(txt)
		}
	}
	if padToEnd && cur < toX {
		out = append(out, declarative.Word{Text: strings.Repeat(" ", toX-cur), Tone: "text", Cut: true})
	}
	return out
}

func lineFields(l line, idx, totalW int, mark stop) []value.Field {
	if l.Rule {
		return []value.Field{declarative.Flag("isRule", true)}
	}
	if len(l.Spots) > 0 && l.Spots[0].only && l.Spots[0].to.Kind == onQueue {
		out := []value.Field{declarative.Flag("isTabs", true)}
		for i := range min(8, min(len(l.Cells), len(l.Spots))) {
			pre, c := fmt.Sprintf("t%d", i), l.Cells[i]
			out = append(out, declarative.Toned(pre, c.text, cmp.Or(c.ink, "muted")), declarative.Text(pre+"id", l.Spots[i].to.ID), declarative.Flag(pre+"on", c.bold))
		}
		return out
	}
	placed := placedCells(l.Cells, totalW)
	if idx == mark.line {
		on := mark.spot
		preEnd, midEnd := max(0, on.x-1), min(totalW, on.x+on.w)
		out := []value.Field{
			declarative.Flag("isMarked", true), declarative.Flag("hasPre", preEnd > 0), declarative.Words("pre", sliceWords(placed, 0, preEnd, true)...),
			declarative.Text("midKind", on.to.Kind), declarative.Text("midID", on.to.ID), declarative.Words("mid", sliceWords(placed, on.x, midEnd, true)...),
			declarative.Flag("hasPost", midEnd < totalW), declarative.Words("post", sliceWords(placed, midEnd, totalW, false)...),
		}
		for _, s := range l.Spots {
			if s.to != on.to {
				side := "post"
				if s.x < on.x {
					side = "pre"
				}
				out = append(out, declarative.Text(side+"Kind", s.to.Kind), declarative.Text(side+"ID", s.to.ID))
			}
		}
		return out
	}
	if len(l.Spots) == 2 {
		splitX := l.Spots[1].x - 1
		return []value.Field{
			declarative.Flag("twoSpots", true),
			declarative.Text("preKind", l.Spots[0].to.Kind), declarative.Text("preID", l.Spots[0].to.ID), declarative.Words("pre", sliceWords(placed, 0, splitX, true)...),
			declarative.Text("postKind", l.Spots[1].to.Kind), declarative.Text("postID", l.Spots[1].to.ID), declarative.Words("post", sliceWords(placed, splitX, totalW, false)...),
		}
	}
	out := []value.Field{declarative.Words("words", sliceWords(placed, 0, totalW, false)...)}
	if len(l.Spots) == 1 {
		out = append(out, declarative.Text("midKind", l.Spots[0].to.Kind), declarative.Text("midID", l.Spots[0].to.ID))
	}
	return out
}
