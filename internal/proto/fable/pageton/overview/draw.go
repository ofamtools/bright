package overview

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

var agentCols = []ui.Col{
	{Title: "Agent", W: 16},
	{Title: "Model", W: 11, Drop: 64},
	{Title: "Task", W: 6},
	{Title: "Doing"},
	{Title: "Tokens", W: 8, Right: true, Drop: 84},
	{Title: "Time", W: 7, Right: true},
}

func (v *view) Draw(p kit.Pen) {
	body := ui.Shell(p, "Overview", "bright · 8 panes", v.status(), &v.toast)
	v.cards(body.Sub(0, 0, body.W(), 3))
	rest := body.Sub(0, 4, body.W(), body.H()-4)
	switch {
	case rest.W() >= 108:
		side := 52
		v.table(rest.Sub(0, 0, rest.W()-side-4, rest.H()))
		v.pipelines(rest.Sub(rest.W()-side, 0, side, rest.H()))
	case rest.H() >= len(v.pipes)+6:
		ph := len(v.pipes) + 1
		v.table(rest.Sub(0, 0, rest.W(), rest.H()-ph-1))
		v.pipelines(rest.Sub(0, rest.H()-ph, rest.W(), ph))
	default:
		v.table(rest)
	}
	v.help.Draw(p, "Overview", v.keys())
}

// cards draws name, value and a rule under the picked card. The value is the
// loudest thing on the page; the rule is the only focus mark.
func (v *view) cards(p kit.Pen) {
	c := p.Pal()
	w := kit.Clamp(p.W()/len(groups), 8, 18)
	for i, g := range groups {
		x, n := i*w, v.count(g)
		name, ink := c.TextDim, c.Text
		if n == 0 {
			ink = c.Muted
		} else if g.name == "Blocked" || g.name == "Failed" {
			ink = c.Rose
		} else if g.name == "Needs input" {
			ink = c.Amber
		}
		if i == v.card {
			name = c.Text
			p.Put(x, 2, strings.Repeat("━", w-2), p.Focus())
		}
		p.Cell(x, 0, w-2, strings.ToUpper(g.name), name)
		if v.loading > 0 {
			ui.Skeleton(p, x, 1, 3)
			continue
		}
		p.Bold(x, 1, strconv.Itoa(n), ink)
	}
}

func (v *view) table(p kit.Pen) {
	c := p.Pal()
	slots := ui.Fit(agentCols, p.W())
	ui.Head(p, 0, agentCols, slots, -1, "", false)
	rows := v.slice()
	area := p.Sub(0, 1, p.W(), p.H()-1)
	if v.loading > 0 {
		for y := 0; y < min(3, area.H()); y++ {
			for _, s := range slots {
				ui.Skeleton(area, s.X, y, s.W-y*2%5)
			}
		}
		return
	}
	if len(rows) == 0 {
		ui.Empty(area, "No "+lower(groups[v.card].name)+" agents",
			"Nothing in this group needs you.", "h/l picks another group.")
		return
	}
	extra := 0
	if v.details {
		extra = 3
	}
	from, to := v.row.Window(len(rows), max(area.H()-extra, 1))
	at, y := v.row.At(len(rows)), 0
	for i := from; i < to; i++ {
		a := rows[i]
		line, ly := area, y
		if i == at {
			line, ly = area.Select(y, true), 0
		}
		word, ink := kit.Word(area, a.State)
		for _, s := range slots {
			text, fg := "", c.Text
			switch agentCols[s.Col].Title {
			case "Agent":
				text = a.Name
			case "Model":
				text, fg = a.Model, c.TextDim
			case "Task":
				text, fg = a.Task, c.TextDim
			case "Doing":
				text, fg = a.Note, c.TextDim
				if a.State != "working" {
					text, fg = ui.Words(word)+" · "+a.Note, ink
				}
			case "Tokens":
				text, fg = ui.Count(a.Tokens), c.TextDim
			case "Time":
				text, fg = ui.Span(a.Mins), c.TextDim
			}
			ui.Field(line, ly, agentCols, s, text, fg)
		}
		y++
		if i == at && v.details {
			v.detail(area.Sub(2, y, area.W()-2, 3), a)
			y += 3
		}
	}
}

// detail is the drill-down under the selected row: the values a row truncates.
func (v *view) detail(p kit.Pen, a sample.Agent) {
	c := p.Pal()
	pairs := [][2]string{
		{"Doing", a.Note},
		{"Pane", a.ID + " · " + a.Model + " · " + ui.Words(a.State)},
		{"Used", ui.Count(a.Tokens) + " tokens in " + ui.Span(a.Mins)},
	}
	for i, kv := range pairs {
		p.Put(0, i, kv[0], c.Muted)
		p.Cell(7, i, p.W()-7, kv[1], c.Text)
	}
}

func (v *view) pipelines(p kit.Pen) {
	c := p.Pal()
	p.Attr(0, 0, "PIPELINES", c.TextDim, 0)
	nameW := kit.Clamp(p.W()-34, 10, 16)
	barW := kit.Clamp(p.W()-nameW-28, 6, 14)
	for i, pl := range v.pipes {
		y := i + 1
		if y >= p.H() {
			return
		}
		done, cur := 0, pl.Stages[len(pl.Stages)-1]
		for j := len(pl.Stages) - 1; j >= 0; j-- {
			switch pl.Stages[j].State {
			case "done":
				done++
			case "running", "failed":
				cur = pl.Stages[j]
			}
		}
		if pl.State == "queued" {
			cur = pl.Stages[0]
		}
		x := p.Cell(0, y, nameW, pl.Name, c.Text) + 2
		if v.loading > 0 {
			ui.Skeleton(p, x, y, barW)
			continue
		}
		ink := c.TextDim
		switch pl.State {
		case "running":
			ink = c.Cyan
		case "failed":
			ink = c.Rose
		}
		x = ui.Meter(p, x, y, barW, float64(done)/float64(len(pl.Stages)), ink) + 1
		x = p.Right(x, y, 3, strconv.Itoa(done)+"/"+strconv.Itoa(len(pl.Stages)), c.TextDim) + 2
		word, wink := kit.Word(p, pl.State)
		state := word
		switch pl.State {
		case "running":
			state = kit.Spinner(v.spin+v.age) + " " + cur.Name + " " + ui.Clock(cur.Secs)
		case "failed":
			state = "✗ " + cur.Name + " failed"
		case "done":
			state = "✓ done"
		case "queued":
			state = "○ queued"
		}
		p.Cell(x, y, p.W()-x, state, wink)
	}
}
