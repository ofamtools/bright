package pullreq

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

var checkColumns = []sheet.Col{
	{Title: "CHECK", W: 15},
	{Title: "RESULT", W: 9},
	{Title: "TIME", W: 6, Right: true},
	{Title: "NOTE", Min: 30, Drop: 1},
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	word, fg := sheet.State(c, v.pr.State)
	note := sheet.Cell{Text: word, FG: fg}
	if v.tab == tabDiff {
		note = sheet.Cell{Text: "hunk " + strconv.Itoa(v.hunk+1) + "/" + strconv.Itoa(len(hunks)), FG: c.TextDim}
	}
	sheet.Address(p, note, "bright", "prs", "#"+strconv.Itoa(v.pr.Num))
	v.tabRow(p.Sub(1, 2, p.W()-2, 1))

	body := p.Sub(0, 4, p.W(), p.H()-5)
	switch v.tab {
	case tabOverview:
		v.overview(body)
	case tabChecks:
		v.checkTable(body)
	case tabDiff:
		v.drawDiff(body)
	}

	foot := p.Sub(1, p.H()-1, p.W()-2, 1)
	if v.confirm {
		x := foot.Put(0, 0, "Merge #"+strconv.Itoa(v.pr.Num)+" into main? ", c.Amber)
		foot.Bold(x, 0, "[y/N]", c.Text)
	} else {
		v.toast.Draw(foot, 0, 0, foot.W())
	}
	if v.board.HelpOpen() {
		v.board.DrawHelp(p)
	}
}

// tabRow names the tabs with their jump keys. Too narrow for all of them, it
// shows the active one and its place.
func (v *view) tabRow(p kit.Pen) {
	c := p.Pal()
	if p.W() < 58 {
		x := p.Attr(0, 0, tabNames[v.tab], p.Focus(), vt.AttrBold|vt.AttrUnderline)
		p.Put(x, 0, "  "+strconv.Itoa(v.tab+1)+"/"+strconv.Itoa(tabCount), c.TextDim)
		return
	}
	x := 0
	for i, name := range tabNames {
		label := name + " [" + strconv.Itoa(i+1) + "]"
		if i == v.tab {
			x = p.Attr(x, 0, label, p.Focus(), vt.AttrBold|vt.AttrUnderline)
		} else {
			x = p.Put(x, 0, label, c.TextDim)
		}
		x += 3
	}
}

// checksWord sums the checks up in one word and a count.
func (v *view) checksWord(c render.Palette) (string, vt.Color) {
	tally := strconv.Itoa(v.reported()) + " of " + strconv.Itoa(len(v.checks)) + " reported"
	switch {
	case v.run > 0:
		return "running  " + tally, c.Text
	case v.failing():
		return "FAIL  " + tally, c.Rose
	case v.reported() < len(v.checks):
		return "PARTIAL  " + tally, c.Amber
	}
	return "pass  " + tally, c.TextDim
}

func (v *view) overview(p kit.Pen) {
	c := p.Pal()
	const label = 6
	p.Bold(1, 0, v.pr.Title, c.Text)
	y := 2
	merge := []string{"ready: m merges into main"}
	if v.pr.State == "merged" {
		merge = []string{"merged into main"}
	}
	for i, b := range v.blockers() {
		if i == 0 {
			merge = nil
		}
		merge = append(merge, "waits for "+b)
	}
	for i, m := range merge {
		name := ""
		if i == 0 {
			name = "Merge"
		}
		sheet.Field(p, y, label, name, m, c.Text)
		y++
	}
	word, fg := v.checksWord(c)
	sheet.Field(p, y, label, "Checks", word, fg)
	task := "none"
	for _, a := range sample.Agents() {
		if a.Name == v.pr.Author {
			task = a.Task
		}
	}
	sheet.Field(p, y+1, label, "Branch", sheet.Tail(v.pr.Branch, p.W()-label-14)+" into main", c.Text)
	sheet.Field(p, y+2, label, "Author", v.pr.Author+" for "+task, c.Text)
	sheet.Field(p, y+3, label, "Size", "+"+sheet.Num(v.pr.Add)+"  -"+sheet.Num(v.pr.Del), c.Text)
	sheet.Field(p, y+4, label, "Opened", sheet.Ago(v.pr.Mins)+" ago", c.Text)
	// Prose is the one thing that wraps, in a column narrow enough to read.
	for i, line := range sheet.Wrap(why, min(p.W()-2, 72)) {
		p.Put(1, y+6+i, line, c.TextDim)
	}
}

const why = "Moves the terminal mux into a daemon that outlives the TUI. Clients dial a Unix socket; " +
	"a stale socket is unlinked and dialled once more, so a crashed daemon no longer blocks the next start."

func (v *view) checkTable(p kit.Pen) {
	c := p.Pal()
	word, fg := v.checksWord(c)
	x := p.Put(1, 0, word, fg)
	if v.run > 2 {
		t := v.run - 1
		p.Put(x+2, 0, kit.Spinner(v.run)+" "+strconv.Itoa(t/10)+"."+strconv.Itoa(t%10)+"s", c.TextDim)
	}
	lay := sheet.Fit(checkColumns, p.W())
	lay.Head(p, 1, -1, false)
	y := 2
	for _, ch := range v.checks {
		result, ink := sheet.State(c, ch.state)
		took := sheet.Dur(ch.secs)
		switch ch.state {
		case "passing":
			result, ink = "pass", c.TextDim
		case "running":
			took = ""
		case "":
			result, ink, took = "NO REPORT", c.Amber, ""
		}
		lay.Row(p, y, []sheet.Cell{
			{Text: ch.name, FG: c.Text}, {Text: result, FG: ink},
			{Text: took, FG: c.TextDim}, {Text: ch.note, FG: c.TextDim},
		})
		y++
		// Without room for the note column, the note goes under its row.
		if !lay.Shows(3) && ch.note != "" {
			p.Put(3, y, ch.note, c.TextDim)
			y++
		}
	}
}
