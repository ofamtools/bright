package detail

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

// field is one label and value pair of the summary. copy is the plain value.
type field struct {
	label, value, copy string
	ink                vt.Color
	gap                bool // a blank line before: a new group
}

func (v *view) fields() []field {
	r := v.rec()
	passed, failed, running := tally(r.checks)
	checks := "✓ " + strconv.Itoa(passed) + " of " + strconv.Itoa(len(r.checks)) + " passed"
	switch {
	case failed > 0:
		checks = "✗ " + strconv.Itoa(failed) + " of " + strconv.Itoa(len(r.checks)) + " failed"
	case running > 0:
		checks = "… " + strconv.Itoa(running) + " of " + strconv.Itoa(len(r.checks)) + " running"
	}
	out := []field{
		{label: "State", value: r.pr.State},
		{label: "Checks", value: checks},
		{label: "Branch", value: r.pr.Branch},
		{label: "Author", value: r.pr.Author},
		{label: "Opened", value: ui.Span(r.pr.Mins) + " ago"},
		{label: "Changes", value: "+" + ui.Count(r.pr.Add) + "  −" + ui.Count(r.pr.Del) + "  in " + ui.Plural(len(r.files), "file")},
	}
	if r.task.ID != "" {
		out = append(out, field{label: "Task", value: r.task.ID + "  " + r.task.Title, copy: r.task.ID, gap: true})
	}
	if r.agent.ID != "" {
		out = append(out, field{label: "Agent", value: r.agent.Name + " · " + r.agent.Model + " · " + ui.Words(r.agent.State), copy: r.agent.Name})
	}
	for i := range out {
		if out[i].copy == "" {
			out[i].copy = out[i].value
		}
	}
	return out
}

func (v *view) status() ui.Status {
	r := v.rec()
	_, failed, running := tally(r.checks)
	st := ui.Status{State: "Connected", Context: "#" + strconv.Itoa(r.pr.Num) + " · " + tabs[v.tab]}
	switch {
	case running > 0:
		st.Tone, st.State, st.Spin = ui.Busy, ui.Plural(running, "check")+" running", v.spin
	case failed > 0:
		st.Tone, st.State = ui.Fail, ui.Plural(failed, "check")+" failed"
	}
	if v.log {
		st.Context += " · " + r.checks[v.cur[1].At(len(r.checks))].name + " log"
	}
	return st
}

func (v *view) Draw(p kit.Pen) {
	r := v.rec()
	where := strconv.Itoa(v.at+1) + " of " + strconv.Itoa(len(v.recs))
	body := ui.Shell(p, "Pull request", where, v.status(), &v.toast)
	body = body.Sub(0, 0, min(body.W(), 96), body.H()) // long lines stay readable on wide windows
	c := p.Pal()
	x := body.Put(0, 0, "#"+strconv.Itoa(r.pr.Num)+"  ", c.TextDim)
	body.Sub(x, 0, body.W()-x, 1).Bold(0, 0, r.pr.Title, c.Text)
	if v.log {
		v.drawLog(body.Sub(0, 2, body.W(), body.H()-2))
	} else {
		v.tabBar(body.Sub(0, 2, body.W(), 2))
		area := body.Sub(0, 5, body.W(), body.H()-5)
		switch v.tab {
		case 0:
			v.summary(area)
		case 1:
			v.checks(area)
		default:
			v.files(area)
		}
	}
	v.help.Draw(p, "Pull request", v.keys())
}

// tabBar underlines the open tab; the others stay quiet.
func (v *view) tabBar(p kit.Pen) {
	c := p.Pal()
	r := v.rec()
	passed, _, _ := tally(r.checks)
	names := []string{tabs[0], tabs[1] + " " + strconv.Itoa(passed) + "/" + strconv.Itoa(len(r.checks)), tabs[2] + " " + strconv.Itoa(len(r.files))}
	x := 0
	for i, name := range names {
		if i == v.tab {
			p.Bold(x, 0, name, c.Text)
			p.Put(x, 1, strings.Repeat("━", kit.Width(name)), p.Focus())
		} else {
			p.Put(x, 0, name, c.TextDim)
		}
		x += kit.Width(name) + 4
	}
}

func (v *view) summary(p kit.Pen) {
	c := p.Pal()
	fields := v.fields()
	from, to := v.cur[0].Window(len(fields), p.H())
	roomy := p.H() > len(fields)+1
	at, y := v.cur[0].At(len(fields)), 0
	for i := from; i < to; i++ {
		f := fields[i]
		if f.gap && roomy {
			y++
		}
		line, ly := p, y
		if i == at {
			line, ly = p.Select(y, true), 0
		}
		ink := c.Text
		switch {
		case strings.HasPrefix(f.value, "✗"):
			ink = c.Rose
		case strings.HasPrefix(f.value, "…"):
			ink = c.Cyan
		}
		line.Put(1, ly, f.label, c.TextDim)
		line.Cell(11, ly, line.W()-12, f.value, ink)
		y++
	}
}

var checkCols = []ui.Col{{Title: "", W: 1}, {Title: "Check", W: 12}, {Title: "Result"}, {Title: "Time", W: 7, Right: true}}

func (v *view) checks(p kit.Pen) {
	c := p.Pal()
	r := v.rec()
	grid := p.Sub(1, 0, p.W()-2, p.H())
	slots := ui.Fit(checkCols, grid.W())
	ui.Head(grid, 0, checkCols, slots, -1, "", false)
	at := v.cur[1].At(len(r.checks))
	for i, ch := range r.checks {
		line, y := p, i+1
		if i == at {
			line, y = p.Select(y, true), 0
		}
		sign, word, ink := "✓", "passed", c.TextDim
		switch ch.state {
		case "failed":
			sign, word, ink = "✗", "FAILED", c.Rose
			if ch.optional {
				word = "FAILED · optional, does not block the merge"
			}
		case "running":
			sign, word, ink = kit.Spinner(v.spin), "running", c.Cyan
		}
		cells := line.Sub(1, 0, line.W()-2, line.H())
		for j, text := range []string{sign, ch.name, word, ui.Clock(ch.secs)} {
			fg := ink
			if j == 1 {
				fg = c.Text
			}
			ui.Field(cells, y, checkCols, slots[j], text, fg)
		}
	}
}

var fileCols = []ui.Col{{Title: "File"}, {Title: "Added", W: 7, Right: true}, {Title: "Removed", W: 7, Right: true}, {Title: "Share", W: 14, Drop: 60}}

func (v *view) files(p kit.Pen) {
	c := p.Pal()
	r := v.rec()
	grid := p.Sub(1, 0, p.W()-2, p.H())
	slots := ui.Fit(fileCols, grid.W())
	ui.Head(grid, 0, fileCols, slots, -1, "", false)
	at := v.cur[2].At(len(r.files))
	total := max(r.pr.Add+r.pr.Del, 1)
	for i, f := range r.files {
		line, y := p, i+1
		if i == at {
			line, y = p.Select(y, true), 0
		}
		cells := line.Sub(1, 0, line.W()-2, line.H())
		for _, s := range slots {
			switch fileCols[s.Col].Title {
			case "File":
				ui.Field(cells, y, fileCols, s, f.path, c.Text)
			case "Added":
				ui.Field(cells, y, fileCols, s, "+"+ui.Count(f.add), c.Emerald)
			case "Removed":
				ui.Field(cells, y, fileCols, s, "−"+ui.Count(f.del), c.Rose)
			default:
				ui.Meter(cells, s.X, y, s.W, float64(f.add+f.del)/float64(total), c.TextDim)
			}
		}
	}
}

// drawLog is one step down the stack: the crumb says where esc leads back to.
func (v *view) drawLog(p kit.Pen) {
	c := p.Pal()
	ch := v.rec().checks[v.cur[1].At(len(v.rec().checks))]
	x := p.Put(0, 0, "Checks › ", c.TextDim)
	x = p.Bold(x, 0, ch.name, c.Text)
	if ch.state == "running" {
		p.Put(x, 0, "  "+kit.Spinner(v.spin)+" running "+ui.Clock(ch.secs), c.Cyan)
	}
	for i, l := range ch.log {
		ink := c.TextDim
		switch {
		case strings.HasPrefix(l, "✗"), strings.HasPrefix(l, "FAIL"):
			ink = c.Rose
		case strings.HasPrefix(l, "$"):
			ink = c.Text
		}
		p.Put(2, 2+i, l, ink)
	}
}
