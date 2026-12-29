package laneboard

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

func (b *board) Draw(p kit.Pen) {
	c := p.Pal()
	x := p.Bold(1, 0, "Lanes", c.Text)
	state, fg := "updated "+strconv.Itoa(b.age)+"s ago", c.TextDim
	if b.paused {
		state, fg = "‖ paused, data is "+strconv.Itoa(b.age)+"s old", c.Amber
	}
	p.Put(x+2, 0, state, fg)
	sel := b.lanes[b.index()]
	note := "rows sort by latest report; your lane is followed by id"
	if b.rounds > 0 {
		note = "refresh " + strconv.Itoa(b.rounds) + ": " + strconv.Itoa(b.movedN) + " rows moved, still on " + sel.agent.ID + " " + sel.agent.Name
	}
	p.Put(1, 1, note, c.Muted)
	body := p.Sub(0, 2, p.W(), p.H()-2)
	if p.W() < wideFrom {
		if b.detail {
			b.drawDetail(body)
		} else {
			b.drawList(body)
		}
		return
	}
	lw := min(max(p.W()*3/5, 46), 62)
	b.drawList(body.Sub(0, 0, lw, body.H()))
	b.drawDetail(body.Sub(lw, 0, p.W()-lw, body.H()))
}

func (b *board) drawList(p kit.Pen) {
	c := p.Pal()
	in := p.Panel("running lanes", "", !b.detail)
	w := in.W()
	nameW := kit.Clamp(w-27, 10, 20)
	head := func(x int, s string) { in.Put(x, 0, s, c.Muted) }
	head(0, "moved")
	head(6, "lane")
	head(7+nameW, "state")
	in.Right(15+nameW, 0, 5, "quiet", c.Muted)
	in.Right(21+nameW, 0, 6, "tok/m", c.Muted)
	top := kit.Clamp(b.index()-(in.H()-1)+1, 0, len(b.lanes))
	for i := top; i < len(b.lanes) && i-top+1 < in.H(); i++ {
		l, row, y := b.lanes[i], in, i-top+1
		if l.agent.ID == b.sel {
			row = in.Select(y, !b.detail)
			y = 0
		}
		switch {
		case l.moved > 0:
			row.Put(0, y, "▲"+strconv.Itoa(l.moved), c.Cyan)
		case l.moved < 0:
			row.Put(0, y, "▼"+strconv.Itoa(-l.moved), c.TextDim)
		}
		row.Cell(6, y, nameW, l.agent.Name, c.Text)
		word, fg := kit.Word(row, strings.Replace(l.agent.State, "needs_input", "waiting", 1))
		row.Cell(7+nameW, y, 7, word, fg)
		row.Right(15+nameW, y, 5, ageText(l.quiet), c.TextDim)
		row.Right(21+nameW, y, 6, rateText(l.rate), c.TextDim)
	}
}

func (b *board) drawDetail(p kit.Pen) {
	c := p.Pal()
	l := b.lanes[b.index()]
	in := p.Panel(l.agent.ID+" "+l.agent.Name, "", b.detail)
	task := l.agent.Task
	for _, t := range sample.Tasks() {
		if t.ID == l.agent.Task {
			task += " " + t.Title
		}
	}
	in.Put(0, 0, task, c.Text)
	in.Put(0, 1, l.agent.Model+" · "+strconv.Itoa(l.agent.Mins)+" min run", c.TextDim)
	rate := rateText(l.rate) + " tokens/min"
	if l.rate < 0 {
		rate = "no sample (not zero)"
	}
	in.Put(0, 2, rate, c.TextDim)
	in.Put(0, 3, "log, newest first", c.Muted)
	off := b.scroll[l.agent.ID]
	for i := 0; 4+i < in.H() && off+i < len(l.log); i++ {
		in.Put(0, 4+i, "· "+l.log[off+i], c.TextDim)
	}
}
