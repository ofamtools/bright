package fleet

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/render"
)

var columns = []sheet.Col{
	{Title: "PANE", W: 4, Drop: 1},
	{Title: "AGENT", Min: 12},
	{Title: "STATE", W: 8},
	{Title: "MODEL", W: 10, Drop: 3},
	{Title: "TASK", W: 5, Drop: 4},
	{Title: "AGE", W: 4, Right: true, Drop: 2},
	{Title: "TOKENS", W: 8, Right: true},
}

// sortedColumn maps a sort to the column that shows its arrow. Pane order is
// the order without a sort, so it has none.
var sortedColumn = [sortCount]int{-1, 6, 5}

const sideW = 42

func cells(c render.Palette, a sample.Agent) []sheet.Cell {
	word, fg := sheet.State(c, a.State)
	text := c.Text
	if a.State == "done" || a.State == "idle" {
		text = c.TextDim
	}
	return []sheet.Cell{
		{Text: a.ID, FG: c.TextDim}, {Text: a.Name, FG: text}, {Text: word, FG: fg},
		{Text: a.Model, FG: c.TextDim}, {Text: a.Task, FG: c.TextDim},
		{Text: sheet.Ago(a.Mins), FG: c.TextDim}, {Text: sheet.Tokens(a.Tokens), FG: text},
	}
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	order := v.ordered()
	at := v.index(order)
	v.cur.Set(at)

	note := sheet.Cell{Text: strconv.Itoa(at+1) + "/" + strconv.Itoa(len(order)), FG: c.TextDim}
	switch {
	case v.frozen:
		note = sheet.Cell{Text: "PAUSED  " + strconv.Itoa(v.held) + " held  " + note.Text, FG: c.Amber, Bold: true}
	case v.loading > 2:
		t := v.loading - 1
		note.Text = kit.Spinner(v.loading) + " loading " + strconv.Itoa(t/10) + "." + strconv.Itoa(t%10) + "s  " + note.Text
	}
	if v.drilled {
		sheet.Address(p, note, "bright", "agents", order[at].Name)
		detail(p.Sub(0, 2, p.W(), p.H()-3), order[at])
	} else {
		sheet.Address(p, note, "bright", "agents")
		table := p.Sub(0, 2, p.W(), p.H()-3)
		if p.W() >= 110 {
			table = p.Sub(0, 2, p.W()-sideW-2, p.H()-3)
			for y := 2; y < p.H()-1; y++ {
				p.Put(p.W()-sideW-1, y, "│", c.Border)
			}
			side := p.Sub(p.W()-sideW, 2, sideW, p.H()-3)
			side.Bold(1, 0, order[at].Name, c.Text)
			detail(side.Sub(0, 2, side.W(), side.H()-2), order[at])
		}
		v.table(table, order, at)
	}

	foot := p.Sub(1, p.H()-1, p.W()-2, 1)
	if v.confirm {
		x := foot.Put(0, 0, "Stop "+order[at].Name+"? Its work so far is kept. ", c.Amber)
		foot.Bold(x, 0, "[y/N]", c.Text)
	} else {
		v.toast.Draw(foot, 0, 0, foot.W())
	}
	if v.board.HelpOpen() {
		v.board.DrawHelp(p)
	}
}

func (v *view) table(p kit.Pen, order []sample.Agent, at int) {
	lay := sheet.Fit(columns, p.W())
	lay.Head(p, 0, sortedColumn[v.sort], v.sort == sortTokens)
	body := p.Sub(0, 1, p.W(), p.H()-1)
	from, to := v.cur.Window(len(order), body.H())
	for i := from; i < to; i++ {
		row := body.Sub(0, i-from, body.W(), 1)
		if i == at {
			row = body.Select(i-from, true)
		}
		lay.Row(row, 0, cells(p.Pal(), order[i]))
	}
}

// detail shows every field of one agent, also the ones a narrow table drops.
func detail(p kit.Pen, a sample.Agent) {
	c := p.Pal()
	word, fg := sheet.State(c, a.State)
	task := a.Task
	for _, t := range sample.Tasks() {
		if t.ID == a.Task {
			task += "  " + t.Title
		}
	}
	pr := "none yet"
	for _, r := range sample.PRs() {
		if r.Author == a.Name {
			pr = "#" + strconv.Itoa(r.Num) + "  " + r.State + ", checks " + r.Checks
		}
	}
	const label = 6
	sheet.Field(p, 0, label, "State", word, fg)
	y := 1
	for i, line := range sheet.Wrap(a.Note, p.W()-label-4) {
		name := ""
		if i == 0 {
			name = "Doing"
		}
		sheet.Field(p, y, label, name, line, c.Text)
		y++
	}
	sheet.Field(p, y+1, label, "Pane", a.ID, c.Text)
	sheet.Field(p, y+2, label, "Model", a.Model, c.Text)
	sheet.Field(p, y+3, label, "Task", task, c.Text)
	sheet.Field(p, y+4, label, "PR", pr, c.Text)
	sheet.Field(p, y+5, label, "Age", sheet.Ago(a.Mins), c.Text)
	sheet.Field(p, y+6, label, "Tokens", sheet.Num(a.Tokens), c.Text)
}
