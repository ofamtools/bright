package alertrule

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
)

const valueX = 12

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	x := p.Bold(1, 0, "Alert rule", c.Text) + 2
	switch {
	case v.left > 0:
		x = p.Put(x, 0, kit.Spinner(v.frame)+" saving r"+strconv.Itoa(v.rev+1), c.Cyan)
		if v.draft() != v.sent {
			p.Put(x, 0, " · newer text goes next", c.Amber)
		}
	case v.draft() != v.saved:
		p.Put(x, 0, "● not saved yet", c.Amber)
	default:
		p.Put(x, 0, "✓ saved r"+strconv.Itoa(v.rev), c.Emerald)
	}
	in := p.Sub(0, 1, p.W(), fields+len(v.theirs)+2).Panel("changes save by themselves", "", true)
	y := 0
	for i := range fields {
		label, fg := "  "+labels[i], c.TextDim
		if i == v.focus {
			label, fg = "› "+labels[i], p.Focus()
		}
		in.Bold(0, y, label, fg)
		val, w := v.text[i].Text(), in.W()-valueX
		switch {
		case i > fCommand && i == v.focus:
			in.Put(valueX, y, "‹ "+val+" ›", c.Text)
		case i <= fCommand && i == v.focus:
			v.text[i].Draw(in, valueX, y, w, true, "empty")
		default:
			in.Cell(valueX, y, w, val, c.Text)
		}
		y++
		if t := v.theirs[i]; t != "" {
			in.Put(valueX, y, "hers: "+t, c.Amber)
			y++
		}
	}
	below := 1 + fields + len(v.theirs) + 2
	if v.note != "" {
		p.Put(1, below, v.note, c.Amber)
	}
	p.Put(1, below+2, "what it does", c.Muted)
	d := v.draft()
	p.Put(1, below+3, "when "+d[fMatch]+", tell "+d[fNotify], c.TextDim)
	for i, cmd := range strings.Split(d[fCommand], newline) {
		p.Put(1, below+4+i, "run  "+cmd, c.TextDim)
	}
}
