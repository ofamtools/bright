package opus

import (
	"fmt"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// spanRow is one timed piece of a run: a step, or something inside a step.
type spanRow struct {
	name  string
	kind  string // step, model, tool, wait, person
	from  int    // seconds from the start of the run
	to    int
	depth int
	path  bool // on the longest chain, so shortening it shortens the run
	cost  int  // cents
	text  string
}

// waterfall is a pipeline run drawn against time.
type waterfall struct {
	rows   []spanRow
	at     cursor
	from   int
	to     int
	path   bool
	closed map[string]bool
}

func newWaterfall() proto.Component {
	return newComponent(proto.KindRecord, "Run timeline",
		"Where the time of run 412 went. Zoom into a step with z, or press c to see only what made the run slow.",
		&waterfall{to: 320, closed: map[string]bool{}, rows: []spanRow{
			{"fetch issues", "step", 0, 22, 0, true, 0, "50 open issues, read in 3 pages."},
			{"gh issue list", "tool", 1, 21, 1, true, 0, "3 calls, 7 seconds each. GitHub was slow."},
			{"find duplicates", "step", 22, 96, 0, true, 13, "3 likely duplicates among 50 issues."},
			{"claude compares", "model", 24, 70, 1, true, 9, "18.2k tokens in, 1.1k out."},
			{"gh search", "tool", 30, 44, 1, false, 0, "Ran beside the model; it cost no extra time."},
			{"claude decides", "model", 70, 95, 1, true, 4, "6.0k tokens in, 0.4k out."},
			{"label issues", "step", 96, 312, 0, true, 37, "Stopped at its $0.50 limit after 41 of 50 issues."},
			{"claude, batch 1", "model", 98, 158, 1, true, 14, "25 issues."},
			{"rate limited", "wait", 158, 206, 1, true, 0, "Anthropic answered 429; the retry waited 48 seconds."},
			{"claude, batch 2", "model", 206, 250, 1, true, 23, "16 issues, then the limit was reached."},
			{"waiting for you", "person", 250, 310, 1, true, 0, "Asked to raise the limit. No answer in 60 seconds."},
			{"write summary", "step", 312, 312, 0, false, 0, "Did not run, because the step before it failed."},
		}})
}

func (w *waterfall) shown() []spanRow {
	var out []spanRow
	parent := ""
	for _, r := range w.rows {
		if r.depth == 0 {
			parent = r.name
		}
		if (r.depth > 0 && w.closed[parent]) || (w.path && !r.path) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func (w *waterfall) zoomed() bool { return w.from != 0 || w.to != 320 }

func (w *waterfall) hints() []proto.Hint {
	out := keys("j/k", "move", "z", "zoom in", "enter", "fold step")
	if w.path {
		out = append(out, keys("c", "show all")...)
	} else {
		out = append(out, keys("c", "slowest chain")...)
	}
	if w.zoomed() {
		out = append(out, keys("left/right", "pan", "esc", "whole run")...)
	}
	return out
}

func (w *waterfall) handle(k keymap.Key) bool {
	rows := w.shown()
	if w.at.move(k, len(rows)) {
		return true
	}
	w.at.clamp(len(rows))
	r := rows[w.at.at()]
	switch k.Name {
	case "z":
		if r.to > r.from {
			pad := max((r.to-r.from)/10, 1)
			w.from, w.to = max(r.from-pad, 0), min(r.to+pad, 320)
		}
	case "left", "h":
		w.pan(-1)
	case "right", "l":
		w.pan(1)
	case "enter", "space":
		w.fold(r)
	case "c":
		w.path = !w.path
		for i, other := range w.shown() {
			if other.name == r.name {
				w.at.set(i)
			}
		}
	case "esc":
		if !w.zoomed() {
			return false
		}
		w.from, w.to = 0, 320
	default:
		return false
	}
	return true
}

func (w *waterfall) pan(dir int) {
	size := w.to - w.from
	w.from = min(max(w.from+dir*max(size/6, 1), 0), 320-size)
	w.to = w.from + size
}

// fold closes the step of a row and keeps the cursor on that step.
func (w *waterfall) fold(r spanRow) {
	parent := ""
	for _, other := range w.rows {
		if other.depth == 0 {
			parent = other.name
		}
		if other.name == r.name {
			break
		}
	}
	w.closed[parent] = !w.closed[parent]
	for i, other := range w.shown() {
		if other.name == parent {
			w.at.set(i)
		}
	}
}

// stamp is a moment in the run; unlike a duration, zero is a real one.
func stamp(secs int) string { return fmt.Sprintf("%d:%02d", secs/60, secs%60) }

func spanColor(kind string, p render.Palette) vt.Color {
	switch kind {
	case "model":
		return p.Violet
	case "tool":
		return p.Cyan
	case "wait":
		return p.Rose
	case "person":
		return p.Amber
	}
	return p.TextDim
}

func (w *waterfall) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 12, p) {
		return
	}
	in := c.sub(1, 0, c.w()-2, c.h())
	in.spans(0, 0, in.w(), bo("nightly-triage, run 412", p.Text), tx("   ✗ failed", p.Rose), tx("   5m 12s", p.TextDim), tx("   $0.50", p.TextDim))
	w.drawSummary(in.sub(0, 2, in.w(), 2), p)

	rows := w.shown()
	w.at.clamp(len(rows))
	nameW := min(max(in.w()/4, 20), 28)
	chart := titled(in.sub(0, 5, in.w(), in.h()-11), "Timeline", true, p, tx(fmt.Sprintf("%s to %s", stamp(w.from), stamp(w.to)), p.Muted))
	area := chart.sub(nameW, 0, chart.w()-nameW-7, chart.h())
	for i := range 5 {
		x := i * (area.w() - 1) / 4
		at := w.from + (w.to-w.from)*i/4
		label := stamp(at)
		area.text(min(x, area.w()-width(label)), 0, label, p.Muted)
		area.vline(x, 1, area.h()-1, '┊', mix(p.Border, p.Bg, 15))
	}
	list := chart.sub(0, 1, chart.w(), chart.h()-1)
	from, to := w.at.window(len(rows), list.h())
	for y, r := range rows[from:to] {
		w.drawRow(list.sub(0, y, list.w(), 1), r, from+y == w.at.at(), nameW, p)
	}
	w.drawDetail(in.sub(0, in.h()-5, in.w(), 4), rows[w.at.at()], p)
	keyBar(c, w.hints(), p)
}

// drawSummary splits the whole run by what it was spent on.
func (w *waterfall) drawSummary(c canvas, p render.Palette) {
	total := map[string]int{}
	for _, r := range w.rows {
		if r.depth > 0 && r.path {
			total[r.kind] += r.to - r.from
		}
	}
	names := map[string]string{"model": "agents thinking", "tool": "tools", "wait": "rate limits", "person": "waiting for you"}
	kinds := []string{"model", "tool", "wait", "person"}
	x, lx := 0, 0
	for _, k := range kinds {
		n := total[k] * c.w() / 312
		c.hline(x, 0, n, '▀', spanColor(k, p))
		x += n
		if c.w() < 90 {
			names[k] = map[string]string{"model": "agents", "tool": "tools", "wait": "limits", "person": "you"}[k]
		}
		lx = c.spans(lx, 1, 40, tx("■ ", spanColor(k, p)), tx(names[k], p.TextDim), tx(" "+clockText(total[k]), p.Text)) + 3
	}
}

func (w *waterfall) drawRow(c canvas, r spanRow, here bool, nameW int, p render.Palette) {
	fg := p.TextDim
	if here {
		c.wash(0, 0, c.w(), 1, p.FocusBg)
		c.cell(0, 0, '▌', p.Focus, 0)
	}
	if here || r.depth == 0 {
		fg = p.Text
	}
	mark := "  "
	if r.depth == 0 {
		mark = "▾ "
		if w.closed[r.name] {
			mark = "▸ "
		}
		if r.from == r.to {
			mark = "· "
		}
	}
	c.spans(1+r.depth*2, 0, nameW-3-r.depth*2, tx(mark, p.Muted), span{r.name, fg, boldIf(r.depth == 0)})
	c.right(c.w(), 0, tx(clockText(r.to-r.from), p.TextDim))
	if r.from == r.to {
		c.text(nameW, 0, "did not run", p.Muted)
		return
	}
	area := c.sub(nameW, 0, c.w()-nameW-7, 1)
	scale := float64(area.w()) / float64(w.to-w.from)
	x0, x1 := int(float64(r.from-w.from)*scale), int(float64(r.to-w.from)*scale+0.5)
	x0, x1 = max(x0, 0), min(max(x1, x0+1), area.w())
	glyph := '■'
	if r.depth == 0 {
		glyph = '━'
	}
	area.hline(x0, 0, x1-x0, glyph, spanColor(r.kind, p))
}

func (w *waterfall) drawDetail(c canvas, r spanRow, p render.Palette) {
	c.spans(0, 0, c.w(), tx("■ ", spanColor(r.kind, p)), bo(r.name, p.Text), tx("   "+r.kind, p.Muted))
	c.put(2, 1, c.w()-2, r.text, p.TextDim, 0)
	x := c.spans(2, 2, c.w()-2, tx("from ", p.Muted), tx(stamp(r.from), p.Text), tx(" to ", p.Muted), tx(stamp(r.to), p.Text))
	if r.cost > 0 {
		x = c.spans(x+3, 2, 20, tx("cost ", p.Muted), tx(fmt.Sprintf("$%.2f", float64(r.cost)/100), p.Text))
	}
	if r.path && r.to > r.from {
		c.spans(x+3, 2, c.w()-x-3, tx("on the slowest chain", p.Muted))
	}
}
