package eventlog

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

func stamp(seq int) string {
	s := 9*3600 + seq*7
	two := func(n int) string { return strconv.Itoa(n/10) + strconv.Itoa(n%10) }
	return two(s/3600%24) + ":" + two(s/60%60) + ":" + two(s%60)
}

func levelInk(p kit.Pen, level string) (string, vt.Color) {
	c := p.Pal()
	switch level {
	case "warn":
		return "WARN", c.Amber
	case "fail":
		return "FAIL", c.Rose
	}
	return "info", c.Muted
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	list := v.visible()
	x := p.Bold(1, 0, "Events", c.Text) + 2
	if v.follow {
		p.Put(x, 0, "▶ FOLLOWING", c.Emerald)
	} else {
		fresh := len(list) - position(list, v.seen+1)
		if len(list) == 0 || list[len(list)-1].seq <= v.seen {
			fresh = 0
		}
		p.Bold(x, 0, "‖ PAUSED · "+strconv.Itoa(fresh)+" new below", c.Amber)
	}
	p.Right(p.W()-21, 0, 20, strconv.Itoa(len(list))+" of "+strconv.Itoa(len(v.events))+" lines", c.TextDim)
	if v.typing || !v.filter.Empty() {
		p.Put(1, 1, "/", c.Text)
		v.filter.Draw(p, 3, 1, p.W()-4, v.typing, "level, source or text")
	} else {
		p.Put(1, 1, "newest 500 are kept", c.Muted)
	}
	body := p.Sub(0, 2, p.W(), p.H()-2).Panel("lines", "", !v.typing && !v.open)
	if len(list) == 0 {
		body.Put(0, 0, "no line matches; esc clears the filter", c.TextDim)
		return
	}
	v.drawRows(body, list)
	if v.open {
		v.drawLine(p, list[position(list, v.sel)])
	}
}

func (v *view) drawRows(p kit.Pen, list []event) {
	c := p.Pal()
	h, sel := p.H(), position(list, v.sel)
	top := position(list, v.top)
	if v.follow {
		top = len(list) - h
	}
	top = min(top, sel)
	top = max(top, sel-h+1)
	top = kit.Clamp(top, 0, len(list)-h)
	v.top = list[top].seq
	for y := 0; y < h && top+y < len(list); y++ {
		e, row, ry := list[top+y], p, y
		if top+y == sel {
			row, ry = p.Select(y, !v.typing && !v.open), 0
		}
		word, fg := levelInk(row, e.level)
		row.Put(0, ry, stamp(e.seq), c.TextDim)
		row.Put(10, ry, word, fg)
		row.Cell(16, ry, 8, e.src, c.TextDim)
		row.Cell(26, ry, row.W()-26, escaped(e.body), c.Text)
	}
}

// drawLine shows one event whole, wrapped by cells.
func (v *view) drawLine(p kit.Pen, e event) {
	c := p.Pal()
	w := min(p.W()-4, 70)
	var lines []string
	for rest := escaped(e.body); rest != ""; {
		cut := runewidth.Truncate(rest, w-4, "")
		if cut == "" {
			break
		}
		lines, rest = append(lines, cut), strings.TrimPrefix(rest, cut)
	}
	in := p.Modal(w, len(lines)+5, "line "+strconv.Itoa(e.seq))
	in.Put(0, 0, stamp(e.seq)+" · "+e.level+" · "+e.src, c.TextDim)
	for i, l := range lines {
		in.Put(0, 1+i, l, c.Text)
	}
	if strings.ContainsAny(e.body, "\x1b\a") {
		in.Put(0, len(lines)+2, "! control bytes are shown, not run", c.Amber)
	}
}
