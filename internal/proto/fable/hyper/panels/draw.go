package panels

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/o-term/vt"
)

// Draw gives each panel its fixed place. When the screen is narrow, only the
// panel with the keys stays; the others come back with their selection.
func (b *browser) Draw(p kit.Pen) {
	list, i := b.current()
	body := p.Sub(0, 0, p.W(), p.H()-1)
	narrow := body.W() < 72 || body.H() < 16
	b.drawStatus(p.Sub(0, p.H()-1, p.W(), 1), list, i, narrow)
	switch {
	case b.zoom && i >= 0:
		b.drawDetail(body, list[i], true)
	case narrow:
		if b.panel == panelChecks && i >= 0 {
			b.drawChecks(body, list[i])
		} else {
			b.drawPRs(body, list, i)
		}
	default:
		left := body.W() * 60 / 100
		checksH := 7
		b.drawPRs(body.Sub(0, 0, left, body.H()-checksH), list, i)
		if i >= 0 {
			b.drawChecks(body.Sub(0, body.H()-checksH, left, checksH), list[i])
			b.drawDetail(body.Sub(left, 0, body.W()-left, body.H()), list[i], false)
		} else {
			body.Sub(0, body.H()-checksH, left, checksH).Panel("Checks", "", false)
			body.Sub(left, 0, body.W()-left, body.H()).Panel("Detail", "", false)
		}
	}
}

func (b *browser) drawStatus(p kit.Pen, list []sample.PR, i int, narrow bool) {
	c := look.Of(p)
	switch {
	case b.asking && i >= 0:
		x := p.Bold(1, 0, "Close #"+strconv.Itoa(list[i].Num)+"? ", c.Warn)
		p.Put(x, 0, "It leaves this list. u brings it back.", c.Text)
	case b.typing:
		x := p.Bold(1, 0, "filter ", c.Text)
		b.filter.Draw(p, x, 0, p.W()-x-1, true, "number, title, branch or state")
	case b.said != "":
		p.Put(1, 0, b.said, c.Muted)
	case narrow:
		p.Put(1, 0, "1 of 3 panels fits: tab and enter", c.Faint)
	default:
		p.Put(1, 0, "the detail follows the panel that has the keys", c.Faint)
	}
}

func (b *browser) drawPRs(p kit.Pen, list []sample.PR, at int) {
	c := look.Of(p)
	right := "sort: " + sorts[b.order].name
	if !b.filter.Empty() {
		right = "filter \"" + b.filter.Text() + "\": " + strconv.Itoa(len(list)) + " of " + strconv.Itoa(len(b.prs))
	}
	in := p.Panel("Pull requests", right, b.panel == panelPRs)
	if n := len(b.closed); len(b.prs) == 0 && n > 0 {
		in.Put(2, 1, "All pull requests are closed.", c.Text)
		in.Put(2, 2, "u reopens #"+strconv.Itoa(b.closed[n-1].Num)+".", c.Muted)
		return
	}
	if len(list) == 0 {
		in.Put(2, 1, "No pull request matches \""+b.filter.Text()+"\".", c.Text)
		in.Put(2, 2, "esc drops the filter.", c.Muted)
		return
	}
	titleW := max(in.W()-2-5-7-9, 6)
	in.Put(2, 0, kit.Pad("NUM", 5)+kit.Pad("TITLE", titleW)+kit.Pad("STATE", 7)+"CHECKS", c.Faint)
	rows := in.Sub(0, 1, in.W(), in.H()-1)
	var cur kit.Cursor
	cur.Set(at)
	from, to := cur.Window(len(list), rows.H())
	for n := from; n < to; n++ {
		pr, y := list[n], n-from
		row := rows.Sub(0, y, rows.W(), 1)
		if n == at {
			row = rows.Select(y, b.panel == panelPRs)
		}
		x := look.Mark(row, 0, 0, n == at, b.panel == panelPRs)
		x = row.Cell(x, 0, 5, "#"+strconv.Itoa(pr.Num), c.Muted)
		x = row.Cell(x, 0, titleW-1, pr.Title, c.Text) + 1
		x = row.Cell(x, 0, 7, pr.State, c.Muted)
		word := overall(b.checks[pr.Num])
		mark, col := look.State(row, word)
		row.Cell(x, 0, 9, mark+" "+word, col)
	}
}

func (b *browser) drawChecks(p kit.Pen, pr sample.PR) {
	c := look.Of(p)
	cs := b.checks[pr.Num]
	in := p.Panel("Checks of #"+strconv.Itoa(pr.Num), "", b.panel == panelChecks)
	cur := b.checkAt[pr.Num]
	from, to := cur.Window(len(cs), in.H())
	for n := from; n < to; n++ {
		ck, y := cs[n], n-from
		row := in.Sub(0, y, in.W(), 1)
		if n == cur.At(len(cs)) {
			row = in.Select(y, b.panel == panelChecks)
		}
		x := look.Mark(row, 0, 0, n == cur.At(len(cs)), b.panel == panelChecks)
		state, took := ck.state, look.Secs(ck.secs)
		if _, busy := b.pending[rerun{pr.Num, ck.name}]; busy {
			state, took = "running", kit.Spinner(b.spin)+" again"
		} else if ck.secs == 0 {
			took = "-"
		}
		mark, col := look.State(row, state)
		x = row.Cell(x, 0, 10, ck.name, c.Text)
		x = row.Cell(x, 0, 10, mark+" "+state, col)
		x = row.Cell(x, 0, 9, took, c.Muted)
		if ck.optional {
			row.Cell(x, 0, 9, "optional", c.Faint)
		}
	}
}

// drawDetail shows what is selected in the panel that has the keys.
func (b *browser) drawDetail(p kit.Pen, pr sample.PR, zoomed bool) {
	c := look.Of(p)
	cs := b.checks[pr.Num]
	if b.panel == panelChecks {
		ck := cs[b.checkAt[pr.Num].At(len(cs))]
		in := p.Panel("Check "+ck.name, "#"+strconv.Itoa(pr.Num), zoomed)
		state := ck.state
		if _, busy := b.pending[rerun{pr.Num, ck.name}]; busy {
			state = "running"
		}
		mark, col := look.State(in, state)
		y := field(in, 0, "State", mark+" "+state, col)
		took := look.Secs(ck.secs)
		if ck.secs == 0 || state == "running" {
			took = "not done yet"
		}
		y = field(in, y, "Took", took, c.Text)
		need := "required to merge"
		if ck.optional {
			need = "optional: does not block a merge"
		}
		y = field(in, y, "Needed", need, c.Text)
		in.Put(0, y+1, "LAST OUTPUT", c.Faint)
		for n, line := range ck.log {
			in.Put(0, y+2+n, line, c.Muted)
		}
		return
	}
	in := p.Panel("Detail", "#"+strconv.Itoa(pr.Num), zoomed)
	y := 0
	for _, line := range look.Wrap(pr.Title, in.W()) {
		in.Bold(0, y, line, c.Text)
		y++
	}
	y = field(in, y+1, "State", pr.State, c.Text)
	y = field(in, y, "Branch", pr.Branch, c.Text)
	y = field(in, y, "Author", pr.Author, c.Text)
	y = field(in, y, "Opened", look.Ago(pr.Mins)+" ago", c.Text)
	y = field(in, y, "Size", "+"+strconv.Itoa(pr.Add)+" -"+strconv.Itoa(pr.Del)+" lines", c.Text)
	look.Gauge(in, 9, y, min(in.W()-9, 22), pr.Add, pr.Add+pr.Del, c.OK)
	failed, passed, other := tally(cs)
	mark, col := look.State(in, overall(cs))
	sum := mark + " " + strconv.Itoa(passed) + " passed"
	if failed > 0 {
		sum += ", " + strconv.Itoa(failed) + " failed"
	}
	if other > 0 {
		sum += ", " + strconv.Itoa(other) + " not done"
	}
	field(in, y+2, "Checks", sum, col)
}

// field draws one label and value on shared edges and returns the next row.
func field(p kit.Pen, y int, label, value string, fg vt.Color) int {
	p.Put(0, y, label, look.Of(p).Muted)
	p.Put(9, y, value, fg)
	return y + 1
}
