package release

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const eighths = " ▏▎▍▌▋▊▉"

// bar draws done/total as a bar of w cells with eighth-cell steps.
func bar(w, done, total int) string {
	cells := w * 8 * done / max(total, 1)
	full := min(cells/8, w)
	s := strings.Repeat("█", full)
	if full < w {
		s += string([]rune(eighths)[cells%8]) + strings.Repeat(" ", w-full-1)
	}
	return "[" + s + "]"
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	at := v.at()
	note := sheet.Cell{Text: "running " + sheet.Dur(v.clock/10), FG: c.TextDim}
	switch {
	case v.cut:
		note = sheet.Cell{Text: "STALE " + sheet.Dur(v.stale/10) + "  try " + strconv.Itoa(v.stale/retryGap+1) + " of 3", FG: c.Amber, Bold: true}
	case v.failed:
		note = sheet.Cell{Text: "FAIL at " + v.stages[at].name, FG: c.Rose, Bold: true}
	case v.finished():
		note = sheet.Cell{Text: "done in " + sheet.Dur(v.clock/10), FG: c.TextDim}
	}
	sheet.Address(p, note, "bright", "pipelines", "release-0.4")

	body := p.Sub(0, 2, p.W(), p.H()-3)
	switch {
	case body.W() >= 116:
		// Wide: the stages and the output stand side by side.
		v.drawStages(body.Sub(0, 0, 62, body.H()), len(v.stages))
		v.drawPane(body.Sub(64, 0, body.W()-64, body.H()))
	case body.H() >= 18:
		v.drawStages(body, len(v.stages))
		v.drawPane(body.Sub(0, len(v.stages)+1, body.W(), body.H()-len(v.stages)-1))
	default:
		// Short: three stages around the running one, then the output.
		v.drawStages(body, 3)
		v.drawPane(body.Sub(0, 3, body.W(), body.H()-3))
	}

	foot := p.Sub(1, p.H()-1, p.W()-2, 1)
	if v.shown {
		foot.Put(0, 0, "✗ "+v.stages[at].name+": "+v.failedBy, c.Rose)
	} else {
		v.toast.Draw(foot, 0, 0, foot.W())
	}
	if v.board.HelpOpen() {
		v.board.DrawHelp(p)
	}
}

// drawStages shows n stages. Fewer than all means a window around the one
// that runs, with its place in the name column.
func (v *view) drawStages(p kit.Pen, n int) {
	c := p.Pal()
	at := min(v.at(), len(v.stages)-1)
	from := kit.Clamp(at-1, 0, len(v.stages)-n)
	for y := range n {
		i := from + y
		s := v.stages[i]
		name := s.name
		if n < len(v.stages) {
			name = strconv.Itoa(i+1) + "/" + strconv.Itoa(len(v.stages)) + " " + name
		}
		ink := c.Text
		if v.cut || s.state == "done" || s.state == "queued" {
			ink = c.TextDim
		}
		x := p.Cell(1, y, 16, name, ink) + 1
		switch {
		case s.state == "failed":
			p.Put(x, y, "✗  FAIL after "+sheet.Dur(s.secs), c.Rose)
		case s.state == "done":
			p.Put(x, y, "✓  "+sheet.Dur(s.secs), c.TextDim)
		case s.state == "queued":
			p.Put(x+3, y, "queued", c.Muted)
		case s.total == 0:
			p.Put(x, y, v.spinner()+"  "+sheet.Dur(s.secs), ink)
		default:
			pct := 100 * s.done / s.total
			w := kit.Clamp(p.W()-x-30, 8, 24)
			x = p.Put(x, y, v.spinner()+"  "+bar(w, s.done, s.total), ink)
			x = p.Right(x, y, 5, strconv.Itoa(pct)+"%", ink)
			// The count and the time left are the first to go when the row is narrow.
			if p.W()-x >= 14 {
				x = p.Put(x+2, y, sheet.Num(s.done)+"/"+sheet.Num(s.total), c.TextDim)
			}
			if s.name == "test" && p.W()-x >= 10 {
				p.Put(x+2, y, "eta "+sheet.Dur((s.total-s.done)/testsPerTenth/10+1), c.TextDim)
			}
		}
	}
}

// spinner is blank while the link is cut: a frozen frame would look alive.
func (v *view) spinner() string {
	if v.cut {
		return " "
	}
	return kit.Spinner(v.spin)
}

// drawPane is the lower pane: the output, or the message log.
func (v *view) drawPane(p kit.Pen) {
	c := p.Pal()
	title, state, ink := "output", "following", c.TextDim
	switch {
	case v.inLog:
		title, state = "messages", strconv.Itoa(len(v.msgs))+" kept"
	case !v.follow:
		state, ink = "PAUSED  ▾ "+strconv.Itoa(v.unseen)+" new", c.Amber
	}
	// One rule between two panes that both change; its ends name the pane and its state.
	x := p.Bold(1, 0, title, p.Focus())
	stateW := kit.Width(state)
	p.Sub(x+1, 0, p.W()-x-stateW-3, 1).Rule(0)
	p.Put(p.W()-stateW-1, 0, state, ink)

	list := p.Sub(1, 1, p.W()-2, p.H()-1)
	v.page = list.H()
	if v.inLog {
		from := max(len(v.msgs)-list.H(), 0)
		for y, m := range v.msgs[from:] {
			x := list.Put(0, y, clockText(m.at)+"  ", c.Muted)
			list.Put(x, y, strings.TrimSpace(m.mark+" "+m.text), c.Text)
		}
		return
	}
	top := max(len(v.out)-list.H(), 0)
	if !v.follow {
		top = min(v.top, top)
	}
	for y := 0; y < list.H() && top+y < len(v.out); y++ {
		line := v.out[top+y]
		if top+y == 0 && v.dropped > 0 {
			line = "the oldest " + strconv.Itoa(v.dropped) + " lines were dropped"
		}
		ink := c.TextDim
		switch {
		case strings.Contains(line, "✗"):
			ink = c.Rose
		case strings.Contains(line, "✓"):
			ink = c.Text
		}
		list.Put(0, y, line, ink)
	}
}
