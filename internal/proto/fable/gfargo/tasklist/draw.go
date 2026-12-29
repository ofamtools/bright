package tasklist

import (
	"strconv"
	"strings"

	"bright/internal/proto/fable/gfargo/sheet"
	"bright/internal/proto/kit"
	"bright/internal/proto/sample"
	"bright/internal/render"
)

var columns = []sheet.Col{
	{W: 1},
	{Title: "ID", W: 5},
	{Title: "TITLE", Min: 36},
	{Title: "STATUS", W: 11},
	{Title: "PRIO", W: 4, Drop: 1},
	{Title: "PROJECT", W: 9, Drop: 2},
	{Title: "OWNER", W: 15, Drop: 4},
	{Title: "LANES", W: 5, Right: true, Drop: 3},
}

var sortedColumn = [sortCount]int{-1, 4, 3}

func (v *view) cells(c render.Palette, t sample.Task) []sheet.Cell {
	word, fg := sheet.State(c, t.Status)
	text := c.Text
	if t.Status == "done" {
		text = c.TextDim
	}
	cell := func(s string, ink any) sheet.Cell {
		out := sheet.Cell{Text: s, FG: c.TextDim}
		if ink != nil {
			out.FG = text
		}
		if from, to, ok := sheet.Match(v.filter.Text(), s); ok {
			out.Mark = [2]int{from, to}
		}
		return out
	}
	mark := sheet.Cell{}
	if v.marks[t.ID] {
		mark = sheet.Cell{Text: "*", FG: c.Accent, Bold: true}
	}
	status := cell(word, nil)
	status.FG = fg
	owner := t.Owner
	if owner == "" {
		owner = "nobody"
	}
	return []sheet.Cell{
		mark, cell(t.ID, nil), cell(t.Title, true), status, {Text: t.Prio, FG: c.TextDim},
		cell(t.Project, nil), cell(owner, nil), {Text: strconv.Itoa(t.Lanes), FG: c.TextDim},
	}
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	vis := v.visible()
	at := v.cur.At(len(vis))

	note := ""
	if n := len(v.marks); n > 0 {
		note = strconv.Itoa(n) + " marked  "
	}
	if len(vis) > 0 {
		note += strconv.Itoa(at+1) + "/" + strconv.Itoa(len(vis))
	}
	body := p.Sub(0, 2, p.W(), p.H()-3)
	if v.open && len(vis) > 0 {
		sheet.Address(p, sheet.Cell{Text: note, FG: c.TextDim}, "bright", "tasks", vis[at].ID)
		detail(body, vis[at])
	} else {
		sheet.Address(p, sheet.Cell{Text: note, FG: c.TextDim}, "bright", "tasks")
		v.filterLine(p.Sub(1, 1, p.W()-2, 1), len(vis))
		v.table(body, vis, at)
	}

	foot := p.Sub(1, p.H()-1, p.W()-2, 1)
	if v.confirm {
		what := count(len(v.targets()))
		if len(v.marks) > 0 {
			what = "the " + strconv.Itoa(len(v.marks)) + " marked"
		}
		x := foot.Put(0, 0, "Archive "+what+"? u can take it back. ", c.Amber)
		foot.Bold(x, 0, "[y/N]", c.Text)
	} else {
		v.toast.Draw(foot, 0, 0, foot.W())
	}
	if v.board.HelpOpen() {
		v.board.DrawHelp(p)
	}
}

// filterLine shows the query and how many rows it leaves.
func (v *view) filterLine(p kit.Pen, found int) {
	if !v.typing && v.filter.Empty() {
		return
	}
	c := p.Pal()
	tally := strconv.Itoa(found) + "/" + strconv.Itoa(len(v.rows))
	p.Bold(0, 0, "/", p.Focus())
	v.filter.Draw(p, 2, 0, p.W()-kit.Width(tally)-4, v.typing, "type to filter")
	p.Right(0, 0, p.W(), tally, c.TextDim)
}

func (v *view) table(p kit.Pen, vis []sample.Task, at int) {
	c := p.Pal()
	switch {
	case len(v.rows) == 0:
		p.Put(1, 1, "No tasks left: all "+strconv.Itoa(v.total)+" are archived.", c.Text)
		p.Put(1, 2, "u  bring back the last archive", c.TextDim)
		return
	case len(vis) == 0:
		p.Put(1, 1, "No task matches \""+v.filter.Text()+"\" in "+count(len(v.rows))+".", c.Text)
		p.Put(1, 2, "esc  clear the filter", c.TextDim)
		return
	}
	lay := sheet.Fit(columns, p.W())
	lay.Head(p, 0, sortedColumn[v.sort], false)
	body := p.Sub(0, 1, p.W(), p.H()-1)
	from, to := v.cur.Window(len(vis), body.H())
	for i := from; i < to; i++ {
		row := body.Sub(0, i-from, body.W(), 1)
		if i == at {
			row = body.Select(i-from, !v.typing)
		}
		lay.Row(row, 0, v.cells(c, vis[i]))
	}
}

// detail shows all fields of one task, also the columns a narrow list drops.
func detail(p kit.Pen, t sample.Task) {
	c := p.Pal()
	word, fg := sheet.State(c, t.Status)
	agent := "no agent yet"
	for _, a := range sample.Agents() {
		if a.Task == t.ID {
			agent = a.Name + " (" + a.Model + "): " + a.Note
		}
	}
	var docs []string
	for _, d := range sample.Docs() {
		if d.Task == t.ID {
			docs = append(docs, d.Title)
		}
	}
	const label = 7
	y := 0
	for _, line := range sheet.Wrap(t.Title, p.W()-2) {
		p.Bold(1, y, line, c.Text)
		y++
	}
	y++
	sheet.Field(p, y, label, "Status", word, fg)
	sheet.Field(p, y+1, label, "Prio", t.Prio, c.Text)
	sheet.Field(p, y+2, label, "Project", t.Project, c.Text)
	sheet.Field(p, y+3, label, "Lanes", strconv.Itoa(t.Lanes), c.Text)
	y += 4
	for i, line := range sheet.Wrap(agent, p.W()-label-4) {
		sheet.Field(p, y, label, strings.Repeat("Agent", 1-min(i, 1)), line, c.Text)
		y++
	}
	if len(docs) == 0 {
		docs = []string{"none"}
	}
	for i, d := range docs {
		sheet.Field(p, y, label, strings.Repeat("Docs", 1-min(i, 1)), d, c.Text)
		y++
	}
}
