package runs

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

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
	return r.stepLook(r.steps[i], pal)
}

func (r run) stepColor(st page.StepResult, pal render.Palette) vt.Color {
	_, col := r.stepLook(st, pal)
	return col
}

func (r run) stepLook(st page.StepResult, pal render.Palette) (string, vt.Color) {
	switch st.Status {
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

// isTall is a row with a second line, where there is no room beside its name.
func (p *Page) isTall(l line) bool {
	return !p.wide() && l.id() != string(earlier) && l.depth() == 0
}

// rowHeight is the lines of a row with the heading above it and the steps below it.
func (p *Page) rowHeight(i int, first bool) int {
	rows := p.data.rows()
	l, h := rows[i], 1
	if p.isTall(l) {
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
	if l.within() != nil {
		return 0 // what is in it has rows of its own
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
	if n := p.data.bundled(needsYou, atWork, today); n > 0 {
		end = c.Screen.DrawText(end, r.Y, x+w-end, " · ", pal.Muted, pal.Bg, 0)
		c.Screen.DrawText(end, r.Y, x+w-end, plural(n, "run", "runs")+" in them", pal.Muted, pal.Bg, 0)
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
				more := fmt.Sprint(p.data.count(l.section()))
				if l.section() == today && p.data.grouped() {
					more += "  one row for each version"
				}
				heading(c, x, w, string(l.section()), more).draw(y)
				y++
			}
		}
		h := 1
		if p.isTall(l) {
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
	if g, ok := p.onBundle(); ok {
		if !p.open[l.id()] {
			fold = "space its runs"
		}
		out := "enter open it · "
		if l.isSet() {
			out = ""
		}
		if out += fold; !l.isSet() && g.state() == working {
			out += " · v its agent · P pause · x stop"
		}
		return out + " · / find"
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
	if l.depth() > 0 {
		p.drawInside(c, l, x, y, w, bg)
		return
	}
	g, isGroup := l.ofBundle()
	if !isRun && !isPipe && !isGroup {
		fold := "▸"
		if p.open[string(earlier)] || s.Search() != "" {
			fold = "▾"
		}
		end := c.Screen.DrawText(x+2, y, w-2, fold+" EARLIER", pal.Cyan, bg, vt.AttrBold)
		c.Screen.DrawText(end+2, y, w, p.data.away(), pal.Muted, bg, 0)
		return
	}
	rec := target.record()
	switch {
	case isGroup:
		rec = g.about().Record()
	case isRun:
		rec = r.record()
	}
	starred := rec.BoolProp("starred")
	c.Screen.MarkRecord(rec, render.Rect{X: x, Y: y, W: w, H: h})
	c.Screen.DrawStarGutter(x, y, starred, bg, pal)
	nameX := x + render.StarGutterWidth + 2
	right := x + w - ageW
	fg, attr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
	nameW, pipeW, barW := columns(w, p.data.grouped())
	if isPipe {
		fold := "▸"
		if p.open[l.id()] {
			fold = "▾"
		}
		c.Screen.DrawText(nameX-2, y, 1, fold, pal.Muted, bg, 0)
		c.Screen.DrawTruncated(nameX, y, nameW, target.name(), fg, bg, attr)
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
	v := rowOf(l, p.data)
	sign, col := look(v.st, pal)
	c.Screen.DrawText(nameX-2, y, 1, sign, col, bg, vt.AttrBold)
	c.Screen.DrawText(right, y, ageW, fmt.Sprintf("%*s", ageW, domain.AgeSince(v.last, s.Now())), pal.TextDim, bg, 0)
	at := nameX
	if v.label != "" {
		at = c.Screen.DrawTruncated(nameX, y, labelledW, v.label, fg, bg, attr)
		at = max(at+1, nameX+labelledW+1)
		attr &^= vt.AttrBold
	}
	c.Screen.DrawTruncated(at, y, nameX+nameW-at, v.name, fg, bg, attr)
	at, lineY := nameX+nameW+2, y
	c.Screen.DrawTruncated(at, y, min(pipeW, right-1-at), v.kind, pal.Muted, bg, 0)
	at += pipeW + 2
	if h == 2 {
		at, lineY, right = nameX, y+1, x+w+1
	}
	unit, gap := render.SegmentUnit(p.data.segments(), barW)
	bar := r.bar(pal)
	if p.data.grouped() {
		bar = squeeze(stepBar(v.steps, v.stepLook, pal), barW)
		unit, gap = render.SegmentUnit(len(bar), barW)
	}
	c.Screen.DrawSegmentBar(at, lineY, barW, unit, gap, bar, bg)
	at += barW + 1
	if len(v.steps) > 0 || !isGroup {
		c.Screen.DrawText(at, lineY, countW, fmt.Sprintf("%*s", countW, fmt.Sprintf("%d/%d", v.passed, len(v.steps))), pal.TextDim, bg, 0)
	}
	at += countW + 2
	sayCol := pal.TextDim
	if l.section() == needsYou || isGroup && v.st == working {
		sayCol = col
	}
	c.Screen.DrawTruncated(at, lineY, right-1-at, v.says, sayCol, bg, 0)
}

const labelledW = 9 // "v0.3.148"

// rowView is what a row shows of a run, or of a bundle of them.
type rowView struct {
	st                      state
	label, name, kind, says string
	steps                   []page.StepResult
	stepLook                func(page.StepResult, render.Palette) vt.Color
	passed                  int
	last                    time.Time
}

func rowOf(l line, b board) rowView {
	g, isGroup := l.ofBundle()
	r, _ := l.ofRun()
	if isGroup {
		r, _ = g.main()
	}
	v := rowView{st: r.state(), name: r.name(), kind: r.pipeline(), says: r.sentence(), steps: r.parts(), passed: r.passed(), last: r.last()}
	if b.grouped() {
		progress := b.progress(r)
		v.steps, v.stepLook = progress.Steps(), r.stepColor
		if isGroup {
			v.st, v.label, v.name, v.kind, v.says, v.last = g.state(), g.about().Label(), g.about().Name(), g.about().Kind(), g.sentence(progress), g.last()
		}
	}
	return v
}

// drawInside draws a run, or those that made something ready, below what they worked for.
func (p *Page) drawInside(c page.Canvas, l line, x, y, w int, bg vt.Color) {
	pal, g := c.Palette, l.within()
	var name, doer, what string
	var st state
	var ran time.Duration
	fold := ""
	if r, ok := l.ofRun(); ok {
		name, doer, what, st = g.inside(r)
		if ran = r.took(); l.depth() > 1 {
			name = what
			if what = ""; st != done {
				what = r.sentence()
			}
		}
		c.Screen.MarkRecord(r.record(), render.Rect{X: x, Y: y, W: w, H: 1})
	} else {
		name, doer, what, st, ran = g.insideReady()
		if fold = " ▸"; p.open[l.id()] {
			fold = " ▾"
		}
	}
	sign, col := look(st, pal)
	drawTree(c, l.arms(), x+4, y, w-4, bg, sign, col, name+fold, doer, pal.Violet, what, took(ran))
}

// columns are the widths of the name, of the pipeline and of the bar.
func columns(w int, grouped bool) (name, pipe, bar int) {
	switch {
	case w < wideW-4 && grouped:
		return max(16, (w-10)*4/5), max(8, (w-10)/5-2), 16
	case w < wideW-4:
		return max(16, (w-10)*3/5), max(8, (w-10)*2/5-2), 16
	case grouped:
		return w * 40 / 100, w * 12 / 100, max(15, w*12/100)
	}
	return w * 26 / 100, w * 14 / 100, max(15, w*12/100)
}

func (r run) bar(pal render.Palette) []render.Segment { return stepBar(r.steps, r.stepColor, pal) }

func stepBar(steps []page.StepResult, color func(page.StepResult, render.Palette) vt.Color, pal render.Palette) []render.Segment {
	out := make([]render.Segment, len(steps))
	for i, st := range steps {
		out[i] = render.Segment{Rune: '━', FG: color(st, pal), Attr: vt.AttrBold}
		if st.Status == "pending" {
			out[i] = render.Segment{Rune: '─', FG: pal.Muted}
		}
	}
	return out
}

// squeeze makes a bar fit that has more steps than there are cells: each cell shows the last step in
// it that has begun, so that the end of what is done stays right.
func squeeze(bar []render.Segment, w int) []render.Segment {
	n := len(bar)
	if n <= w || w <= 0 {
		return bar
	}
	out := make([]render.Segment, w)
	for i := range out {
		from, to := i*n/w, (i+1)*n/w
		out[i] = bar[from]
		for _, seg := range bar[from:to] {
			if seg.Rune == '━' {
				out[i] = seg
			}
		}
	}
	return out
}

// drawUnfolded draws the steps of an open row as a tree below it.
func (p *Page) drawUnfolded(c page.Canvas, s page.Snapshot, l line, x, y, w, bottom int) int {
	n := p.unfolded(l)
	r, isRun := l.ofRun()
	target, _ := l.ofPipe()
	x, w = x+3*l.depth(), w-3*l.depth()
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

// isList is how a list of data begins, also one that was cut. "[main 1a2b3c] Fix it" is text.
var isList = regexp.MustCompile(`^\[\s*[\[{"\]]`)

// ofData is a word for output that is meant for the next step and not for people.
func ofData(output string) (string, bool) {
	output = strings.TrimSpace(output)
	if !strings.HasPrefix(output, "{") && !isList.MatchString(output) && !strings.HasSuffix(output, "\n}") {
		return "", false
	}
	var data struct{ Answer, Tag, Branch string }
	_ = json.Unmarshal([]byte(output), &data)
	return cmp.Or(oneLine(data.Answer), data.Tag, data.Branch, "done"), true
}

// came is what a step gave, in a few words.
func (r run) came(i int) string {
	p := r.steps[i]
	switch p.Status {
	case "passed":
		if text, ok := ofData(p.Output); ok {
			return text
		}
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
	arm := "├─"
	if i == n-1 {
		arm = "└─"
	}
	drawTree(c, arm, x, y, w, c.Palette.Bg, sign, signCol, name, doer, doerCol, what, long)
}

// drawTree draws a line of a tree. What comes after the name stands in the same columns at any depth.
func drawTree(c page.Canvas, arm string, x, y, w int, bg vt.Color, sign string, signCol vt.Color, name, doer string, doerCol vt.Color, what, long string) {
	pal, end := c.Palette, x+w
	more := render.StringWidth(arm) - 2
	c.Screen.DrawText(x, y, 2+more, arm, pal.Border, bg, 0)
	c.Screen.DrawText(x+3+more, y, 1, sign, signCol, bg, vt.AttrBold)
	const doerW, longW = 11, 8
	nameW := min(34, (w-20)*2/5)
	at := x + 5
	c.Screen.DrawTruncated(at+more, y, nameW-more, name, pal.Text, bg, 0)
	at += nameW + 2
	c.Screen.DrawTruncated(at, y, doerW, doer, doerCol, bg, 0)
	at += doerW + 2
	c.Screen.DrawTruncated(at, y, end-longW-1-at, what, pal.TextDim, bg, 0)
	c.Screen.DrawText(end-longW, y, longW, fmt.Sprintf("%*s", longW, long), pal.Muted, bg, 0)
}
