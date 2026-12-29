package palette

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

var cols = []ui.Col{
	{Title: "Pipeline", W: 16},
	{Title: "Started by", W: 20, Drop: 84},
	{Title: "Progress", W: 12, Drop: 52},
	{Title: "Step", W: 5, Right: true},
	{Title: "Now"},
}

func (v *view) status() ui.Status {
	running, failed := 0, 0
	for _, p := range v.pipes {
		switch p.State {
		case "running":
			running++
		case "failed":
			failed++
		}
	}
	st := ui.Status{State: "Connected", Context: ui.Plural(len(v.pipes), "pipeline") + " · " + strconv.Itoa(running) + " running"}
	if failed > 0 {
		st.Tone, st.State = ui.Fail, strconv.Itoa(failed)+" failed"
	}
	switch {
	case v.confirm:
		st.Context = "waiting for your answer"
	case v.open:
		st.Context = "commands for " + v.pipe().Name
	}
	return st
}

func (v *view) Draw(p kit.Pen) {
	body := ui.Shell(p, "Pipelines", v.pipe().Name, v.status(), &v.toast)
	v.table(body)
	switch {
	case v.confirm:
		v.drawConfirm(p)
	case v.open:
		v.drawPalette(p)
	}
	v.help.Draw(p, "Pipelines", v.keys())
}

func (v *view) table(p kit.Pen) {
	c := p.Pal()
	grid := p.Sub(1, 0, p.W()-2, p.H())
	slots := ui.Fit(cols, grid.W())
	ui.Head(grid, 0, cols, slots, -1, "", false)
	at := v.cur.At(len(v.pipes))
	for i, pl := range v.pipes {
		line, y := p, i+1
		if i == at {
			line, y = p.Select(y, !v.open && !v.confirm), 0
		}
		cells := line.Sub(1, 0, line.W()-2, line.H())
		stage, n := current(pl)
		done, now, ink := n, "○ queued", c.TextDim
		switch pl.State {
		case "running":
			now, ink = kit.Spinner(v.spin)+" "+stage.Name+" "+ui.Clock(stage.Secs), c.Cyan
		case "failed":
			now, ink = "✗ "+stage.Name+" FAILED", c.Rose
		case "cancelled":
			now, ink = "■ cancelled at "+stage.Name, c.Amber
		case "done":
			done, now = len(pl.Stages), "✓ done"
		}
		for _, s := range slots {
			switch cols[s.Col].Title {
			case "Pipeline":
				ui.Field(cells, y, cols, s, pl.Name, c.Text)
			case "Started by":
				ui.Field(cells, y, cols, s, pl.Trigger, c.TextDim)
			case "Progress":
				ui.Meter(cells, s.X, y, s.W, float64(done)/float64(len(pl.Stages)), ink)
			case "Step":
				ui.Field(cells, y, cols, s, strconv.Itoa(done)+"/"+strconv.Itoa(len(pl.Stages)), c.TextDim)
			default:
				ui.Field(cells, y, cols, s, now, ink)
			}
		}
	}
}

// drawPalette lists every command. One that cannot run stays in the list, dim,
// with the reason where its key would be.
func (v *view) drawPalette(p kit.Pen) {
	c := p.Pal()
	rows := v.matches()
	m := p.Modal(min(54, p.W()-2), len(v.commands())+5, v.pipe().Name)
	x := m.Put(0, 0, "› ", m.Focus())
	v.input.Draw(m, x, 0, m.W()-x, true, "type to filter the commands")
	m.Rule(1)
	if len(rows) == 0 {
		m.Put(0, 3, "No command matches "+v.input.Text(), c.Text)
		m.Put(0, 4, "backspace changes the words, esc closes.", c.TextDim)
		return
	}
	at := v.pick.At(len(rows))
	for i, cmd := range rows {
		line, y := m, i+2
		if i == at {
			line, y = m.Select(y, true), 0
		}
		if cmd.why != "" {
			line.Put(1, y, cmd.name, c.Muted)
			line.Right(line.W()-22, y, 21, cmd.why, c.Muted)
			continue
		}
		line.Put(1, y, cmd.name, c.Text)
		line.Right(line.W()-8, y, 7, cmd.key, c.TextDim)
	}
}

// drawConfirm names the run and what cancelling costs. The focus starts on the safe button.
func (v *view) drawConfirm(p kit.Pen) {
	c := p.Pal()
	pl := v.pipe()
	stage, n := current(*pl)
	m := p.Modal(min(56, p.W()-2), 9, "Confirm")
	m.Bold(0, 1, "Cancel "+pl.Name+"?", c.Text)
	m.Cell(0, 3, m.W(), "It is at "+stage.Name+", step "+strconv.Itoa(n+1)+" of "+strconv.Itoa(len(pl.Stages))+".", c.TextDim)
	m.Cell(0, 4, m.W(), "Finished steps stay done; the rest will not run.", c.TextDim)
	button := func(x int, label string, on, danger bool) int {
		ink := c.Text
		if danger {
			ink = c.Rose
		}
		if on {
			return m.Attr(x, 6, "▸ "+label+" ", m.Focus(), vt.AttrReverse|vt.AttrBold)
		}
		return m.Put(x, 6, "  "+label+" ", ink)
	}
	x := button(0, "Keep running", !v.yes, false)
	button(x+2, "Cancel the run", v.yes, true)
}
