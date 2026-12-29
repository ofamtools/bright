package removal

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

func riskInk(p kit.Pen, risk int) vt.Color {
	switch risk {
	case unpushed:
		return p.Pal().Amber
	case dirty:
		return p.Pal().Rose
	}
	return p.Pal().TextDim
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	p.Bold(1, 0, "Worktrees", c.Text)
	p.Right(p.W()-21, 0, 20, strconv.Itoa(len(v.trees))+" on disk", c.TextDim)
	in := p.Sub(0, 1, p.W(), p.H()-3).Panel("lanes", "", v.target == "")
	nameW := 16
	in.Put(0, 0, "worktree", c.Muted)
	in.Put(nameW+2, 0, "what removing would lose", c.Muted)
	at := max(v.find(v.sel), 0)
	top := max(at-(in.H()-1)+1, 0)
	for i := top; i < len(v.trees) && i-top+1 < in.H(); i++ {
		t, row, y := v.trees[i], in, i-top+1
		if t.name == v.sel {
			row, y = in.Select(y, v.target == ""), 0
		}
		row.Cell(0, y, nameW, t.name, c.Text)
		loss, fg := t.loss, riskInk(row, t.risk)
		switch {
		case t.name == v.running:
			loss, fg = kit.Spinner(v.frame)+" removing "+strconv.Itoa(v.done*100/steps)+"%", c.Cyan
		case t.unknown:
			loss, fg = "? unknown: press r to check", c.Amber
		case t.risk == clean:
			loss = "nothing · " + loss
		}
		row.Cell(nameW+2, y, row.W()-nameW-2, loss, fg)
	}
	if v.toast.Shown() {
		v.toast.Draw(p, 1, p.H()-2, p.W()-2)
	} else if v.note != "" {
		p.Put(1, p.H()-1, v.note, c.Amber)
	}
	if i := v.find(v.target); i >= 0 {
		v.drawDialog(p, v.trees[i])
	}
}

func (v *view) drawDialog(p kit.Pen, t tree) {
	c := p.Pal()
	in := p.Modal(min(p.W()-2, 60), 10, "remove "+t.name)
	in.Put(0, 0, "path   "+t.path, c.Text)
	in.Put(0, 1, "branch lane/"+t.name, c.Text)
	switch t.risk {
	case clean:
		in.Put(0, 3, "Nothing is lost: "+t.loss+".", c.TextDim)
		in.Put(0, 4, "u restores it from the branch.", c.TextDim)
	case unpushed:
		in.Put(0, 3, "! "+t.loss+".", c.Amber)
		in.Put(0, 4, "They cannot be restored from the remote.", c.Amber)
	default:
		in.Put(0, 3, "✗ "+t.loss+".", c.Rose)
		in.Put(0, 4, "They are gone for good.", c.Rose)
	}
	switch {
	case v.running == t.name:
		w := in.W() - 6
		n := w * v.done / steps
		for x := range w {
			r, fg := "─", c.Border
			if x < n {
				r, fg = "━", c.Cyan
			}
			in.Put(x, 6, r, fg)
		}
		in.Right(w, 6, 6, strconv.Itoa(v.done*100/steps)+"%", c.Text)
	case t.risk == clean:
		in.Bold(0, 6, "[enter] remove", c.Text)
	case t.risk == unpushed:
		in.Bold(0, 6, "[y] remove and lose them", c.Text)
	default:
		in.Put(0, 6, "type "+t.name+" to remove:", c.TextDim)
		v.typed.Draw(in, 0, 7, in.W(), true, "")
		if v.typed.Text() == t.name {
			in.Right(in.W()-16, 7, 16, "enter removes", c.Rose)
		}
	}
}
