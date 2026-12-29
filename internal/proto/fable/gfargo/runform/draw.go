package runform

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
)

// part is one screen line of the form: a field's label, value or error, the
// start button, or a blank line between groups.
type part struct {
	field         int
	label, value  bool
	err           string
	button, blank bool
}

// parts lists the lines of the form. stacked puts each label above its value,
// for narrow terminals.
func (v *view) parts(stacked bool) []part {
	var out []part
	shown := v.shown()
	for i, f := range shown {
		if f == v.trigger || f == v.notify {
			out = append(out, part{blank: true, field: -1})
		}
		if stacked {
			out = append(out, part{field: i, label: true}, part{field: i, value: true})
		} else {
			out = append(out, part{field: i, label: true, value: true})
		}
		if f.err != "" {
			out = append(out, part{field: i, err: f.err})
		}
	}
	return append(out, part{blank: true, field: -1}, part{field: len(shown), button: true})
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	shown := v.shown()
	note := sheet.Cell{Text: "field " + strconv.Itoa(min(v.focus+1, len(shown))) + "/" + strconv.Itoa(len(shown)), FG: c.TextDim}
	if v.cur() == nil {
		note.Text = "start"
	}
	if n := v.changes(); n > 0 {
		note = sheet.Cell{Text: strconv.Itoa(n) + " changed, not started  " + note.Text, FG: c.Amber}
	}
	sheet.Address(p, note, "bright", "pipelines", "new run")

	body := p.Sub(0, 2, p.W(), p.H()-3)
	form := body
	switch {
	case p.W() >= 100:
		form = body.Sub(0, 0, 58, body.H())
		v.preview(body.Sub(62, 0, body.W()-63, body.H()))
	case body.H() >= 16:
		form = body.Sub(0, 0, body.W(), body.H()-2)
		line := body.Sub(1, body.H()-1, body.W()-2, 1)
		x := line.Put(0, 0, "Will run  ", c.Muted)
		line.Put(x, 0, v.command(), c.TextDim)
	}
	v.form(form)

	foot := p.Sub(1, p.H()-1, p.W()-2, 1)
	if v.confirm {
		x := foot.Put(0, 0, "Drop what you changed since the last start? ", c.Amber)
		foot.Bold(x, 0, "[y/N]", c.Text)
	} else {
		v.toast.Draw(foot, 0, 0, foot.W())
	}
	if v.board.HelpOpen() {
		v.board.DrawHelp(p)
	}
}

func (v *view) form(p kit.Pen) {
	stacked := p.W() < 56
	parts := v.parts(stacked)
	// Scroll so that all lines of the focused field are in view.
	first, last := -1, 0
	for i, pt := range parts {
		if pt.field == v.focus {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	top := kit.Clamp(last-p.H()+1, 0, first)
	const labelW = 24
	for y := 0; y < p.H() && top+y < len(parts); y++ {
		pt := parts[top+y]
		at := 3
		if !stacked {
			at = labelW + 1
		}
		switch {
		case pt.blank:
		case pt.button:
			v.button(p.Sub(1, y, 13, 1))
		case pt.err != "":
			p.Put(at, y, "✗ "+pt.err, p.Pal().Rose)
		default:
			f := v.shown()[pt.field]
			if pt.label {
				v.label(p.Sub(1, y, p.W()-2, 1), f, pt.field == v.focus)
			}
			if pt.value {
				v.value(p.Sub(at, y, p.W()-at-1, 1), f, pt.field == v.focus)
			}
		}
	}
	if top+p.H() < len(parts) {
		p.Right(0, p.H()-1, p.W()-1, "▾ more", p.Pal().TextDim)
	}
}

// label is bold when its field has the focus: one cue that needs no colour,
// and the focus colour on top.
func (v *view) label(p kit.Pen, f *field, focused bool) {
	if focused && !v.confirm {
		p.Bold(0, 0, f.label, p.Focus())
		return
	}
	p.Put(0, 0, f.label, p.Pal().TextDim)
}

func (v *view) value(p kit.Pen, f *field, focused bool) {
	c := p.Pal()
	focused = focused && !v.confirm
	switch f.kind {
	case kindText:
		f.input.Draw(p, 0, 0, p.W(), focused, f.hint)
	case kindFlag:
		box, word := "[ ] ", "no"
		if f.on {
			box, word = "[x] ", "yes"
		}
		x := p.Put(0, 0, box, c.Text)
		p.Put(x, 0, word, c.TextDim)
	case kindPick:
		if !focused {
			p.Put(0, 0, f.opts[f.pick], c.Text)
			return
		}
		// The arrows show only on the focused choice: they name its keys.
		x := p.Put(0, 0, "‹ ", p.Focus())
		x = p.Bold(x, 0, f.opts[f.pick], c.Text)
		x = p.Put(x, 0, " ›", p.Focus())
		p.Put(x, 0, "  "+strconv.Itoa(f.pick+1)+"/"+strconv.Itoa(len(f.opts)), c.Muted)
	}
}

func (v *view) button(p kit.Pen) {
	if v.cur() == nil && !v.confirm {
		p = p.Select(0, true)
	}
	p.Bold(0, 0, "[ Start run ]", p.Pal().Text)
}

// preview shows what the form will start. It is the first thing to go when
// the terminal gets narrower.
func (v *view) preview(p kit.Pen) {
	c := p.Pal()
	p.Put(0, 0, "Will run", c.Muted)
	y := 1
	cmd := strings.ReplaceAll(v.command(), " --", "\n  --")
	for _, line := range strings.Split(cmd, "\n") {
		p.Put(0, y, line, c.Text)
		y++
	}
	p.Put(0, y+1, "Stages", c.Muted)
	for _, pl := range sample.Pipelines() {
		if pl.Name != value(v.pipeline) {
			continue
		}
		for i, st := range pl.Stages {
			p.Put(0, y+2+i, strconv.Itoa(i+1)+"  "+st.Name, c.TextDim)
		}
	}
}
