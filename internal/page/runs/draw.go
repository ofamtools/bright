package runs

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	ageW   = 4 // "12mo"
	countW = 5 // "12/14"
	wideW  = 110
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	gap := gapAbove(c.Area.H)
	c.Area.Y, c.Area.H = c.Area.Y+gap, c.Area.H-gap
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Pipelines needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	hint := ""
	switch p.view {
	case viewList:
		hint = p.drawList(c, s)
	case viewRun:
		hint = p.drawRun(c, s)
	case viewOutput:
		hint = p.drawOutput(c)
	case viewChange:
		hint = p.drawChange(c, s)
	}
	c.Screen.DrawTruncated(r.X+2, r.Y+r.H-1, r.W-4, hint, pal.Muted, pal.Bg, 0)
}

// look is the sign of a run or a step, and its colour.
func look(st state, pal render.Palette) (string, vt.Color) {
	switch st {
	case failed:
		return "✗", pal.Crimson
	case lost, asking, stuck:
		return "?", pal.Orange
	case paused:
		return "‖", pal.Orange
	case working:
		return "●", pal.Amber
	case queued:
		return "◷", pal.Blue
	case done:
		return "✓", pal.Emerald
	case stopped:
		return "–", pal.Zinc
	}
	return "○", pal.Muted
}

// partLook is the sign of step i of a run.
func (r run) partLook(i int, pal render.Palette) (string, vt.Color) {
	switch r.steps[i].Status {
	case "passed":
		return look(done, pal)
	case "failed":
		return look(failed, pal)
	case "cancelled":
		return look(stopped, pal)
	case "running", "needs_input":
		return look(r.st, pal)
	}
	return look("", pal)
}

func whoColor(kind string, pal render.Palette, you bool) vt.Color {
	switch kindOf(kind) {
	case kindAgent:
		return pal.Violet
	case kindCommand:
		return pal.Blue
	case kindBright:
		return pal.Emerald
	}
	if you {
		return pal.Amber
	}
	return pal.Cyan
}

func (p *Page) wide() bool    { return p.lastW >= wideW }
func (p *Page) listRows() int { return max(1, p.lastH-4) }

// rowHeight is the lines of a row with the heading above it and the steps below it.
func (p *Page) rowHeight(i int, first bool) int {
	rows := p.data.rows()
	l, h := rows[i], 1
	if !p.wide() && l.id() != string(earlier) {
		h = 2
	}
	if i == 0 || rows[i-1].section() != l.section() {
		if !first {
			h++
		}
		if l.section() != earlier {
			h++
		}
	}
	return h + p.unfolded(l)
}

func (p *Page) unfolded(l line) int {
	if !p.open[l.id()] {
		return 0
	}
	if r, ok := l.ofRun(); ok {
		return len(r.parts())
	}
	target, _ := l.ofPipe()
	return len(target.steps())
}

func (p *Page) drawList(c page.Canvas, s page.Snapshot) string {
	r, pal, rows := c.Area, c.Palette, p.data.rows()
	x, w := r.X+2, r.W-4
	parts := []struct {
		n    int
		text string
	}{{p.data.count(needsYou), "need you"}, {p.data.count(atWork), "at work"}, {p.data.count(today), "done today"}}
	end := x
	for i, part := range parts {
		fg, attr := pal.TextDim, vt.Attr(0)
		if i == 0 && part.n > 0 {
			fg, attr = pal.Orange, vt.AttrBold
		}
		if i > 0 {
			end = c.Screen.DrawText(end, r.Y, x+w-end, " · ", pal.Muted, pal.Bg, 0)
		}
		if i == 0 && part.n == 1 {
			part.text = "needs you"
		}
		end = c.Screen.DrawText(end, r.Y, x+w-end, fmt.Sprintf("%d %s", part.n, part.text), fg, pal.Bg, attr)
	}
	if len(rows) == 0 {
		text := "There is no pipeline yet. n makes the first one."
		if s.Search() != "" {
			text = "Nothing has “" + s.Search() + "” in it."
		}
		c.Screen.DrawTruncated(x, r.Y+2, w, text, pal.Muted, pal.Bg, 0)
		return "n new pipeline · / find"
	}
	top, cur := p.rows.Top(), p.rows.At(len(rows))
	y, bottom, last := r.Y+2, r.Y+2+p.listRows(), top
	for i := top; i < len(rows) && y < bottom; i++ {
		l := rows[i]
		if i == 0 || rows[i-1].section() != l.section() {
			if i != top {
				y++
			}
			if l.section() != earlier && y < bottom {
				heading(c, x, w, string(l.section()), fmt.Sprint(p.data.count(l.section()))).draw(y)
				y++
			}
		}
		h := 1
		if !p.wide() && l.id() != string(earlier) {
			h = 2
		}
		if y+h > bottom {
			break
		}
		p.drawLine(c, s, l, i, x, y, w, h, i == cur)
		y += h
		y = p.drawUnfolded(c, s, l, x, y, w, bottom)
		last = i
	}
	c.Screen.DrawScrollBadge(x+w, r.Y, top, last-top+1, len(rows), pal, pal.Bg)
	return p.listHint(rows[cur])
}

func (p *Page) listHint(l line) string {
	fold := "space its steps"
	if p.open[l.id()] {
		fold = "space close"
	}
	if r, ok := l.ofRun(); ok {
		out := "enter open · " + fold
		switch r.state() {
		case asking:
			out += " · a it is good"
		case stuck:
			if r.mayNotStart() {
				out += " · a go on without this step"
				break
			}
			out += " · v answer the agent"
		case paused:
			out += " · P go on"
		case working, queued:
			out += " · v its agent · P pause"
		}
		if r.live() {
			out += " · x stop"
		} else {
			out += " · r run again · d put away"
		}
		return out + " · e change · n new · / find"
	}
	if _, ok := l.ofPipe(); ok {
		return "enter change it · " + fold + " · r start it · n new · d put away · / find"
	}
	return "enter show or fold them"
}

// drawLine draws a run, a pipeline, or the row of the earlier runs.
func (p *Page) drawLine(c page.Canvas, s page.Snapshot, l line, i, x, y, w, h int, focused bool) {
	pal := c.Palette
	bg := rowBack(c, x, y, w, h, focused, false)
	hit(c, x, y, w, h, "row", i, 0)
	r, isRun := l.ofRun()
	target, isPipe := l.ofPipe()
	if !isRun && !isPipe {
		fold := "▸"
		if p.open[string(earlier)] || s.Search() != "" {
			fold = "▾"
		}
		end := c.Screen.DrawText(x+2, y, w-2, fold+" EARLIER", pal.Cyan, bg, vt.AttrBold)
		c.Screen.DrawText(end+2, y, w, plural(p.data.count(earlier), "run", "runs"), pal.Muted, bg, 0)
		return
	}
	rec := target.record()
	if isRun {
		rec = r.record()
	}
	starred := rec.BoolProp("starred")
	c.Screen.MarkRecord(rec, render.Rect{X: x, Y: y, W: w, H: h})
	c.Screen.DrawStarGutter(x, y, starred, bg, pal)
	nameX := x + render.StarGutterWidth + 2
	right := x + w - ageW
	fg, attr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
	nameW, pipeW, barW := columns(w)
	if isPipe {
		fold := "▸"
		if p.open[l.id()] {
			fold = "▾"
		}
		c.Screen.DrawText(nameX-2, y, 1, fold, pal.Muted, bg, 0)
		nameEnd := page.DrawRightDots(c.Screen, nameX+10, nameX+nameW, y, rec, bg, pal, s)
		c.Screen.DrawTruncated(nameX, y, max(6, nameEnd-nameX), target.name(), fg, bg, attr)
		on := "works on a task"
		if target.worksOn() != "" {
			on = "works on " + target.worksOn()
		}
		what := cmp.Or(oneLine(target.record().StringProp("description")), "It has "+plural(len(target.steps()), "step", "steps"))
		if h == 2 {
			c.Screen.DrawTruncated(nameX+nameW+2, y, x+w-nameX-nameW-2, on, pal.Cyan, bg, 0)
			c.Screen.DrawTruncated(nameX, y+1, x+w-nameX, what, pal.TextDim, bg, 0)
			return
		}
		at := nameX + nameW + 2
		c.Screen.DrawTruncated(at, y, pipeW, on, pal.Cyan, bg, 0)
		at += pipeW + 2
		you := "you start it"
		c.Screen.DrawText(x+w-len(you), y, len(you), you, pal.Muted, bg, 0)
		c.Screen.DrawTruncated(at, y, x+w-len(you)-2-at, what, pal.TextDim, bg, 0)
		return
	}
	sign, col := look(r.state(), pal)
	c.Screen.DrawText(nameX-2, y, 1, sign, col, bg, vt.AttrBold)
	c.Screen.DrawText(right, y, ageW, fmt.Sprintf("%*s", ageW, domain.AgeSince(r.last(), s.Now())), pal.TextDim, bg, 0)
	nameEnd := page.DrawRightDots(c.Screen, nameX+10, nameX+nameW, y, rec, bg, pal, s)
	c.Screen.DrawTruncated(nameX, y, max(6, nameEnd-nameX), r.name(), fg, bg, attr)
	at, lineY := nameX+nameW+2, y
	c.Screen.DrawTruncated(at, y, min(pipeW, right-1-at), r.pipeline(), pal.Muted, bg, 0)
	at += pipeW + 2
	if h == 2 {
		at, lineY, right = nameX, y+1, x+w+1
	}
	unit, gap := render.SegmentUnit(p.data.segments(), barW)
	c.Screen.DrawSegmentBar(at, lineY, barW, unit, gap, r.bar(pal), bg)
	at += barW + 1
	c.Screen.DrawText(at, lineY, countW, fmt.Sprintf("%*s", countW, fmt.Sprintf("%d/%d", r.passed(), len(r.parts()))), pal.TextDim, bg, 0)
	at += countW + 2
	sayCol := pal.TextDim
	if l.section() == needsYou {
		sayCol = col
	}
	c.Screen.DrawTruncated(at, lineY, right-1-at, r.sentence(), sayCol, bg, 0)
}

// columns are the widths of the name, of the pipeline and of the bar.
func columns(w int) (name, pipe, bar int) {
	if w < wideW-4 {
		return max(16, (w-10)*3/5), max(8, (w-10)*2/5-2), 16
	}
	return w * 26 / 100, w * 14 / 100, max(15, w*12/100)
}

func (r run) bar(pal render.Palette) []render.Segment {
	out := make([]render.Segment, len(r.steps))
	for i := range r.steps {
		_, col := r.partLook(i, pal)
		out[i] = render.Segment{Rune: '━', FG: col, Attr: vt.AttrBold}
		if r.steps[i].Status == "pending" {
			out[i] = render.Segment{Rune: '─', FG: pal.Muted}
		}
	}
	return out
}

// drawUnfolded draws the steps of an open row as a tree below it.
func (p *Page) drawUnfolded(c page.Canvas, s page.Snapshot, l line, x, y, w, bottom int) int {
	n := p.unfolded(l)
	r, isRun := l.ofRun()
	target, _ := l.ofPipe()
	for i := 0; i < n && y < bottom; i, y = i+1, y+1 {
		if isRun {
			r.drawPart(c, i, n, x+4, y, w-4, c.Palette.Bg)
			continue
		}
		st := target.steps()[i]
		what := oneLine(readable(cmp.Or(st.Prompt, st.Command), ""))
		switch kind := kindOf(st.Kind); {
		case kind == kindBright:
			what = brightDoes(st.Action, st.Args, s)
		case kind == kindGate && asksOwner(st.Expect):
			what = "waits until you say that it is good"
		case kind == kindGate:
			what = "looks for “" + st.Expect + "”"
		}
		drawBranch(c, i, n, x+4, y, w-4, "○", c.Palette.Muted, stepName(st.Name), who(st.Kind, st.Harness, st.Expect),
			whoColor(st.Kind, c.Palette, asksOwner(st.Expect)), what, "")
	}
	return y
}

// came is what a step gave, in a few words.
func (r run) came(i int) string {
	p := r.steps[i]
	switch p.Status {
	case "passed":
		lines := strings.Split(clean(p.Output), "\n")
		if kindOf(p.Kind) == kindCommand && len(p.Output) < storedOutput {
			return lastLine(lines)
		}
		for _, line := range lines {
			if line = oneLine(strings.TrimLeft(line, "#*- ")); line != "" {
				return line
			}
		}
	case "failed":
		if i == r.on {
			return r.reason.brief()
		}
	case "needs_input":
		if r.st == asking {
			return "it waits for you"
		}
		if r.mayNotStart() {
			return "off limits on this machine"
		}
		return "it asks you something"
	case "running":
		if r.st == lost {
			return "no sign of life"
		}
		return cmp.Or(r.said, "at work")
	}
	return ""
}

func (r run) drawPart(c page.Canvas, i, n, x, y, w int, bg vt.Color) {
	pal := c.Palette
	sign, col := r.partLook(i, pal)
	doer := r.whoDoes(i)
	drawBranch(c, i, n, x, y, w, sign, col, stepName(r.steps[i].Name), doer, whoColor(r.steps[i].Kind, pal, doer == "you"), r.came(i), took(r.ranFor(i)))
}

func drawBranch(c page.Canvas, i, n, x, y, w int, sign string, signCol vt.Color, name, doer string, doerCol vt.Color, what, long string) {
	pal, arm := c.Palette, "├─"
	if i == n-1 {
		arm = "└─"
	}
	c.Screen.DrawText(x, y, 2, arm, pal.Border, pal.Bg, 0)
	c.Screen.DrawText(x+3, y, 1, sign, signCol, pal.Bg, vt.AttrBold)
	const doerW, longW = 11, 8
	nameW := min(34, (w-20)*2/5)
	at := x + 5
	c.Screen.DrawTruncated(at, y, nameW, name, pal.Text, pal.Bg, 0)
	at += nameW + 2
	c.Screen.DrawTruncated(at, y, doerW, doer, doerCol, pal.Bg, 0)
	at += doerW + 2
	c.Screen.DrawTruncated(at, y, x+w-longW-1-at, what, pal.TextDim, pal.Bg, 0)
	c.Screen.DrawText(x+w-longW, y, longW, fmt.Sprintf("%*s", longW, long), pal.Muted, pal.Bg, 0)
}
