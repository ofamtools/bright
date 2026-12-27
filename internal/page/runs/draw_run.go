package runs

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// standing is the state of a run in the line below its name.
func (r run) standing() string {
	n := len(r.steps)
	switch r.st {
	case failed:
		return fmt.Sprintf("stopped at step %d of %d", r.on+1, n)
	case lost:
		return fmt.Sprintf("no sign of life for %s, in step %d of %d", long(r.silence()), r.on+1, n)
	case asking:
		return fmt.Sprintf("waits for you at step %d of %d", r.on+1, n)
	case stuck:
		if r.needs != "" {
			return fmt.Sprintf("needs a look at step %d of %d", r.on+1, n)
		}
		if r.mayNotStart() {
			return fmt.Sprintf("waits at step %d of %d, which is off limits here", r.on+1, n)
		}
		return fmt.Sprintf("its agent waits for you at step %d of %d", r.on+1, n)
	case paused:
		return fmt.Sprintf("you paused it at step %d of %d", r.on+1, n)
	case working:
		return fmt.Sprintf("at work on step %d of %d", r.on+1, n)
	case queued:
		return r.waitsFor()
	case done:
		return "done"
	}
	if r.wentOn() != "" {
		return fmt.Sprintf("a restart cut it off at step %d of %d", r.on+1, n)
	}
	if r.replaced() {
		return "a newer run took its place"
	}
	return fmt.Sprintf("you stopped it at step %d of %d", r.on+1, n)
}

func (r run) origin(s page.Snapshot) string {
	out := "Started " + long(s.Now().Sub(r.rec.CreatedAt)) + " ago"
	if r.taskID() != "" {
		out += ", on this task"
	} else {
		out += ", without a task"
	}
	if branch := r.rec.StringProp("branch"); branch != "" && r.rec.StringProp("worktreePath") != "" {
		out += ". It works in its own copy of the code, on branch " + branch
	}
	return out + "."
}

func (p *Page) drawRun(c page.Canvas, s page.Snapshot) string {
	a, pal := c.Area, c.Palette
	r, ok := p.onRun()
	if !ok {
		return ""
	}
	x, w := a.X+2, a.W-4
	c.Screen.DrawTruncated(x, a.Y, w, r.name(), pal.Text, pal.Bg, vt.AttrBold)
	end := x
	if r.pipeline() != "" {
		end = c.Screen.DrawTruncated(x, a.Y+1, w/2, r.pipeline(), pal.Cyan, pal.Bg, 0) + 3
	}
	_, col := look(r.state(), pal)
	state := r.standing()
	if !r.live() && r.state() != lost {
		state += ", " + long(s.Now().Sub(r.last())) + " ago"
	}
	c.Screen.DrawTruncated(end, a.Y+1, x+w-end, state, col, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(x, a.Y+2, w, r.origin(s), pal.TextDim, pal.Bg, 0)
	dotRows := page.DrawDetailDots(c.Screen, x, a.Y+3, w, r.record(), pal.Bg, pal, s)

	top, n := a.Y+4+max(0, dotRows-1), len(r.parts())
	bottom := a.Y + a.H - 2
	left := render.Rect{X: x, Y: top, W: w * 42 / 100, H: bottom - top}
	right := render.Rect{X: x + left.W + 3, Y: top, W: w - left.W - 3, H: bottom - top}
	if !p.wide() {
		left.W, left.H = w, min(n+1, max(4, (bottom-top)/3))
		right = render.Rect{X: x, Y: top + left.H + 1, W: w, H: bottom - top - left.H - 1}
	}
	at := p.parts.At(n)
	steps := []block{heading(c, x, left.W, "STEPS", fmt.Sprint(n))}
	for i := range r.parts() {
		steps = append(steps, block{h: 1, focused: i == at, draw: func(y int) {
			bg := rowBack(c, x, y, left.W, 1, i == at && p.side == sideSteps, i == at)
			hit(c, x, y, left.W, 1, "part", i, 0)
			const doerW, longW = 11, 8
			sign, col := r.partLook(i, pal)
			c.Screen.DrawText(x+1, y, 1, sign, col, bg, vt.AttrBold)
			long := x + left.W - longW - 1
			c.Screen.DrawText(long, y, longW, fmt.Sprintf("%*s", longW, took(r.ranFor(i))), pal.Muted, bg, 0)
			doer := r.whoDoes(i)
			c.Screen.DrawTruncated(long-doerW-1, y, doerW, doer, whoColor(r.part(i).Kind, pal, doer == "you"), bg, 0)
			c.Screen.DrawTruncated(x+3, y, long-doerW-2-x-3, stepName(r.part(i).Name), pal.Text, bg, 0)
		}})
	}
	drawStack(c, left, steps)
	if n > 0 {
		drawStack(c, right, p.runSide(c, s, r, at, right))
	}
	out := "enter all it said · tab what now"
	if p.side == sideRight {
		out = "enter does what is marked · tab steps · o all it said"
	} else if len(r.choices()) == 0 {
		out = "enter all it said"
	}
	if r.agentOpen() {
		out += " · v its agent"
	}
	if r.live() {
		out += " · P pause · x stop"
	}
	return out + " · e change the pipeline · esc back"
}

// runSide is what there is to say about step i, and what can be done when the run is at it.
func (p *Page) runSide(c page.Canvas, s page.Snapshot, r run, i int, area render.Rect) []block {
	pal, x, w := c.Palette, area.X, area.W
	var out []block
	if i == r.at() {
		out = append(out, p.whySide(c, r, area)...)
		if choices := r.choices(); len(choices) > 0 {
			out = append(out, heading(c, x, w, "WHAT NOW", ""))
			nameW := 0
			for _, ch := range choices {
				nameW = max(nameW, render.StringWidth(ch.label()))
			}
			for k, ch := range choices {
				focused := p.side == sideRight && k == p.marked
				out = append(out, block{h: 1, focused: focused, draw: func(y int) {
					bg := rowBack(c, x, y, w, 1, focused, false)
					hit(c, x, y, w, 1, "choice", k, 0)
					c.Screen.DrawTruncated(x+1, y, w-1, ch.label(), pal.Text, bg, vt.AttrBold)
					c.Screen.DrawTruncated(x+nameW+4, y, w-nameW-5, ch.text(), pal.TextDim, bg, 0)
				}})
			}
			out = append(out, blank())
		}
	}
	out = append(out, r.howItGoes(c, s, i, x, w)...)
	if i != r.at() || r.state() != failed {
		out = append(out, r.about(c, s, i, x, w)...)
	}
	last, all := p.out.tail(8)
	if p.out.step() != i || all == 0 {
		return out
	}
	out = append(out, heading(c, x, w, "LAST LINES", fmt.Sprintf("%d of %d · o shows all", len(last), all)))
	return append(out, texts(c, x, w, last, pal.TextDim, 0)...)
}

func (p *Page) whySide(c page.Canvas, r run, area render.Rect) []block {
	pal, x, w := c.Palette, area.X, area.W
	var lines []string
	head := "WHY IT STOPPED"
	switch r.state() {
	case failed:
		lines = r.why().full()
	case lost:
		head = "WHY IT IS HERE"
		lines = []string{"Nothing has come from it for " + long(r.silence()) + ", and Bright does not follow it any more.",
			"That happens when Bright is closed or started again during a run."}
	case stuck:
		head = "WHAT IT WAITS FOR"
		lines = []string{r.sentence() + "."}
	default:
		return nil
	}
	out := []block{heading(c, x, w, head, "")}
	most, n := 8, 0
	if area.H < 16 { // leave room for what can be done
		most = 3
	}
	for _, line := range lines {
		col, attr := pal.Text, vt.Attr(0)
		if strings.HasPrefix(line, "✗ ") {
			col = pal.Crimson
		} else if strings.HasPrefix(line, "  ") {
			col = pal.TextDim
		}
		wrapped := render.Wrap(line, w)
		if strings.HasPrefix(line, "  ") {
			for i := range wrapped {
				wrapped[i] = "  " + wrapped[i]
			}
		}
		for _, l := range texts(c, x, w, wrapped, col, attr) {
			if n++; n <= most {
				out = append(out, l)
			}
		}
	}
	return append(out, blank())
}

// about is what step i has to do, when it is done, and what comes after it.
func (r run) about(c page.Canvas, s page.Snapshot, i, x, w int) []block {
	part, plan := r.part(i), r.planned(i)
	out := []block{heading(c, x, w, fmt.Sprintf("STEP %d", i+1), stepName(part.Name))}
	add := func(label, text string, most int) { out = append(out, labelled(c, x, w, label, text, most)...) }
	kind := kindOf(part.Kind)
	switch {
	case plan.Name == "":
		add("Since then", "The pipeline was changed. It no longer has this step.", 2)
	case kind == kindAgent:
		add("Told to", readable(plan.Prompt, r.rec.StringProp("taskTitle")), 6)
		add("Done when", "it says so", 1)
	case kind == kindCommand:
		add("Command", plan.Command, 3)
		add("Done when", "it ends without an error", 1)
	case kind == kindBright:
		add("Bright", brightDoes(plan.Action, plan.Args, s), 2)
	case asksOwner(plan.Expect):
		if plan.Prompt != "" {
			add("You look at", readable(plan.Prompt, r.rec.StringProp("taskTitle")), 5)
		}
		add("Waits for", "you to say that it is good", 1)
	default:
		add("Looks for", "“"+plan.Expect+"” in what came out before", 2)
	}
	if n := part.Attempts; n > 1 {
		add("Tries", fmt.Sprintf("this is try %d", n), 1)
	}
	if i+1 < len(r.steps) {
		add("Then", stepName(r.steps[i+1].Name)+", by "+r.whoDoes(i+1), 1)
	} else {
		add("Then", "the run is done", 1)
	}
	return append(out, blank())
}

func (p *Page) drawOutput(c page.Canvas) string {
	a, pal := c.Area, c.Palette
	r, ok := p.onRun()
	if !ok || p.out.step() >= len(r.parts()) {
		return ""
	}
	x, w := a.X+2, a.W-4
	end := c.Screen.DrawTruncated(x, a.Y, w, stepName(r.part(p.out.step()).Name), pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(end+3, a.Y, x+w-end-3, r.name(), pal.Muted, pal.Bg, 0)
	lines, first, rows := p.out.wrapped(), p.out.first(), p.outputRows()
	if len(lines) == 0 {
		c.Screen.DrawTruncated(x, a.Y+2, w, "This step has said nothing yet.", pal.Muted, pal.Bg, 0)
		return "esc back"
	}
	c.Screen.DrawText(x, a.Y+1, w, plural(len(p.out.all()), "line", "lines"), pal.Muted, pal.Bg, 0)
	shownRows := min(rows, len(lines)-first)
	for i := range shownRows {
		line, col := lines[first+i], pal.TextDim
		if failedTest.MatchString(line) {
			col = pal.Crimson
		}
		c.Screen.DrawText(x, a.Y+3+i, w, line, col, pal.Bg, 0)
	}
	c.Screen.DrawScrollBadge(x+w, a.Y+1, first, shownRows, len(lines), pal, pal.Bg)
	return "j k scroll · gg first · G last · esc back"
}
