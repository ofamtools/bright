package stream

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

func levelColor(p kit.Pen, level int) vt.Color {
	c := look.Of(p)
	return []vt.Color{c.Muted, c.Warn, c.Err}[level]
}

// Draw keeps the controls fixed at the top and the write at the bottom; only
// the lines between them scroll, and only the ones in view are drawn.
func (v *viewer) Draw(p kit.Pen) {
	c := look.Of(p)
	list, at := v.lines()
	p.Bold(1, 0, "Event log", c.Text)
	p.Put(12, 0, "pr-318-babysit", c.Muted)
	state, col := "● FOLLOWING", c.Info
	if !v.follow {
		state, col = "◆ PAUSED  "+strconv.Itoa(v.behind)+" new below", c.Warn
	}
	p.Right(28, 0, p.W()-29, state, col)

	kept, dropped := v.log.kept()
	x := p.Put(1, 1, "level ", c.Faint)
	x = p.Put(x, 1, levelNames[v.level], c.Text) + 3
	x = p.Put(x, 1, "search ", c.Faint)
	sw := min(18, max(p.W()-x-1, 1))
	if v.typing {
		v.search.Draw(p, x, 1, sw, true, "")
	} else if v.search.Empty() {
		p.Cell(x, 1, sw, "none", c.Muted)
	} else {
		p.Cell(x, 1, sw, "\""+v.search.Text()+"\"", c.Text)
	}
	count := strconv.Itoa(len(list)) + " shown"
	if p.W() >= 72 {
		count += ", " + strconv.Itoa(kept) + " kept, " + strconv.Itoa(dropped) + " let go"
	}
	p.Right(x+sw+1, 1, p.W()-x-sw-2, count, c.Faint)
	p.Rule(2)

	body := p.Sub(0, 3, p.W(), p.H()-6)
	drawerH := 0
	if v.drawer != drawerNone {
		drawerH = min(7, body.H()-2)
		d := body.Sub(0, body.H()-drawerH, body.W(), drawerH)
		if v.drawer == drawerErrors {
			v.drawErrors(d)
		} else if at >= 0 {
			v.drawDetails(d, list[at])
		}
	}
	v.drawLines(body.Sub(0, 0, body.W(), body.H()-drawerH), list, at)

	p.Rule(p.H() - 3)
	status, loud := v.op.status(kit.Spinner(v.spin))
	x = p.Put(1, p.H()-2, "write  ", c.Faint)
	statusCol := c.Text
	if loud {
		statusCol = c.Warn
	}
	p.Put(x, p.H()-2, status, statusCol)
	if v.toast.Shown() {
		v.toast.Draw(p, 1, p.H()-1, p.W()-2)
	} else {
		p.Put(1, p.H()-1, "errors stay in the list on e after a message is gone", c.Faint)
	}
}

func (v *viewer) drawLines(p kit.Pen, list []event, at int) {
	c := look.Of(p)
	if at < 0 {
		p.Put(2, 1, "No line matches the level and the search.", c.Text)
		p.Put(2, 2, "v widens the level, esc drops the search. Lines still arrive.", c.Muted)
		return
	}
	v.win.Set(at)
	from, to := v.win.Window(len(list), p.H())
	if v.follow {
		from, to = max(len(list)-p.H(), 0), len(list)
	}
	wide := p.W() >= 64
	for i := from; i < to; i++ {
		e, y := list[i], i-from
		row := p.Sub(0, y, p.W(), 1)
		if i == at && (!v.follow || v.drawer == drawerDetails) {
			row = p.Select(y, v.drawer != drawerErrors)
		}
		x := look.Mark(row, 0, 0, i == at, v.drawer != drawerErrors)
		x = row.Cell(x, 0, 9, clock(e), c.Faint)
		x = row.Cell(x, 0, 6, levelWords[e.level], levelColor(row, e.level))
		if wide {
			x = row.Cell(x, 0, 10, e.src, c.Muted)
		}
		textCol := c.Text
		if e.level == levelInfo {
			textCol = c.Muted
		}
		row.Cell(x, 0, row.W()-x, e.text, textCol)
	}
}

func (v *viewer) drawDetails(p kit.Pen, e event) {
	c := look.Of(p)
	in := p.Panel("Line "+strconv.Itoa(e.seq+1), clock(e), false)
	in.Put(0, 0, "Level", c.Muted)
	in.Put(8, 0, levelWords[e.level], levelColor(in, e.level))
	in.Put(0, 1, "From", c.Muted)
	in.Put(8, 1, e.src+" of pipeline pr-318-babysit", c.Text)
	for i, l := range look.Wrap(e.text, in.W()-8) {
		if i == 0 {
			in.Put(0, 2, "Text", c.Muted)
		}
		in.Put(8, 2+i, l, c.Text)
	}
}

// drawErrors is where an error can be found again after its message is gone.
func (v *viewer) drawErrors(p kit.Pen) {
	c := look.Of(p)
	errs := v.log.failures()
	in := p.Panel("Errors", strconv.Itoa(len(errs))+" kept, newest last", true)
	if len(errs) == 0 {
		in.Put(0, 0, "no errors so far", c.Muted)
		return
	}
	at := v.errAt.At(len(errs))
	from, to := v.errAt.Window(len(errs), in.H())
	for i := from; i < to; i++ {
		e, y := errs[i], i-from
		row := in.Sub(0, y, in.W(), 1)
		if i == at {
			row = in.Select(y, true)
		}
		x := look.Mark(row, 0, 0, i == at, true)
		x = row.Cell(x, 0, 9, clock(e), c.Faint)
		x = row.Cell(x, 0, 10, e.src, c.Muted)
		row.Cell(x, 0, row.W()-x, e.text, c.Err)
	}
}
