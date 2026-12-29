package editor

import (
	"strconv"

	"bright/internal/proto/fable/hyper/look"
	"bright/internal/proto/fable/hyper/settings"
	"bright/internal/proto/kit"
)

func (f *form) Draw(p kit.Pen) {
	c := look.Of(p)
	if f.deleted {
		p.Bold(2, 1, "✓ "+f.target()+" was deleted", c.Text)
		p.Put(2, 3, "Its 7 stages are gone and the run in progress was stopped.", c.Muted)
		p.Put(2, 4, "There is nothing left to edit and nothing to take back.", c.Muted)
		p.Put(2, 6, "This is a sample: r brings it back.", c.Faint)
		return
	}
	body := p.Sub(0, 0, p.W(), p.H()-1)
	changes, problems := f.findings()
	if body.W() >= 76 {
		side, res := 16, 28
		f.drawSections(body.Sub(0, 0, side, body.H()), problems)
		f.drawFields(body.Sub(side, 0, body.W()-side-res, body.H()))
		f.drawResult(body.Sub(body.W()-res, 0, res, body.H()), changes, problems)
	} else {
		// Narrow: a strip names the three panels and the one with the keys is drawn.
		x := 1
		for i, name := range []string{"Sections", settings.Sections()[f.section], "Result ~" + strconv.Itoa(len(changes)) + " ✗" + strconv.Itoa(len(problems))} {
			if i == f.panel {
				x = body.Bold(x, 0, "▸ "+name, p.Focus()) + 2
			} else {
				x = body.Put(x, 0, "  "+name, c.Muted) + 2
			}
		}
		rest := body.Sub(0, 1, body.W(), body.H()-1)
		switch f.panel {
		case panelSections:
			f.drawSections(rest, problems)
		case panelResult:
			f.drawResult(rest, changes, problems)
		default:
			f.drawFields(rest)
		}
	}
	said := f.said
	if said == "" {
		said = "every change is live at once; u takes the last one back"
	}
	p.Put(1, p.H()-1, said, c.Muted)
	if f.asking {
		f.drawAsking(p)
	}
}

func (f *form) drawSections(p kit.Pen, problems []finding) {
	c := look.Of(p)
	in := p.Panel("Sections", "", f.panel == panelSections)
	for i, name := range settings.Sections() {
		row := in.Sub(0, i, in.W(), 1)
		if i == f.section {
			row = in.Select(i, f.panel == panelSections)
		}
		look.Mark(row, 0, 0, i == f.section)
		row.Cell(2, 0, row.W()-5, name, c.Text)
		wrong, changed := 0, 0
		for _, pr := range problems {
			if f.fields[pr.field].Section() == i {
				wrong++
			}
		}
		for _, fl := range f.fields {
			if fl.Section() == i && fl.Changed() {
				changed++
			}
		}
		switch {
		case wrong > 0:
			row.Right(row.W()-3, 0, 3, "✗"+strconv.Itoa(wrong), c.Err)
		case changed > 0:
			row.Right(row.W()-3, 0, 3, "~"+strconv.Itoa(changed), c.Info)
		}
	}
}

func (f *form) drawFields(p kit.Pen) {
	c := look.Of(p)
	active := f.panel == panelFields
	in := p.Panel(settings.Sections()[f.section], "", active)
	focus := f.focused()
	for y, i := range f.inSection() {
		fl := f.fields[i]
		row := in.Sub(0, y, in.W(), 1)
		here := i == focus
		if here && !(f.editing && active) {
			row = in.Select(y, active)
		}
		look.Mark(row, 0, 0, here)
		row.Cell(2, 0, 11, fl.Label(), c.Muted)
		x, w := 13, row.W()-13-2
		switch {
		case here && f.editing:
			f.edit.Draw(row, x, 0, w, active, "empty")
		case fl.Kind() == settings.Toggle && fl.Value() == "on":
			row.Cell(x, 0, w, "[x] on", c.Text)
		case fl.Kind() == settings.Toggle:
			row.Cell(x, 0, w, "[ ] off", c.Muted)
		case fl.Kind() == settings.Choice || fl.Kind() == settings.Number:
			row.Cell(x, 0, w, "‹ "+fl.Value()+" ›", c.Text)
		case fl.Kind() == settings.Action:
			row.Cell(x, 0, w, fl.Value()+"…", c.Err)
		case fl.Value() == "":
			row.Cell(x, 0, w, "empty", c.Faint)
		default:
			row.Cell(x, 0, w, fl.Value(), c.Text)
		}
		switch {
		case fl.Problem(f.get) != "":
			row.Put(row.W()-1, 0, "✗", c.Err)
		case fl.Changed():
			row.Put(row.W()-1, 0, "~", c.Info)
		}
	}
	// What the focused field is for, and what is wrong with it, stays in view.
	fl := f.fields[focus]
	y := len(f.inSection()) + 2
	in.Rule(y - 1)
	for _, l := range look.Wrap(fl.Help(), in.W()-2) {
		in.Put(2, y, l, c.Muted)
		y++
	}
	if pr := fl.Problem(f.get); pr != "" {
		for _, l := range look.Wrap("✗ "+fl.Label()+" "+pr+". The pipeline keeps \""+fl.Good()+"\" until it is right.", in.W()-2) {
			in.Put(2, y+1, l, c.Err)
			y++
		}
	}
}

func (f *form) drawResult(p kit.Pen, changes, problems []finding) {
	c := look.Of(p)
	active := f.panel == panelResult
	in := p.Panel("Result", "", active)
	all := append(append([]finding{}, changes...), problems...)
	at := -1
	if len(all) > 0 {
		at = f.result.At(len(all))
	}
	y := 0
	head := func(n int, one, many, none string) {
		word := many
		if n == 1 {
			word = one
		}
		if n == 0 {
			in.Put(0, y, none, c.Faint)
		} else {
			in.Bold(0, y, strconv.Itoa(n)+" "+word, c.Text)
		}
		y++
	}
	head(len(changes), "change, live", "changes, live", "no changes yet")
	for n, row := range all {
		if n == len(changes) {
			y++
			head(len(problems), "problem", "problems", "no problems")
		}
		line := in.Sub(0, y, in.W(), 1)
		if n == at {
			line = in.Select(y, active)
		}
		look.Mark(line, 0, 0, n == at && active)
		fl := f.fields[row.field]
		if row.problem != "" {
			line.Cell(2, 0, line.W()-2, "✗ "+fl.Label(), c.Err)
			for _, l := range look.Wrap(row.problem, in.W()-4) {
				y++
				in.Put(4, y, l, c.Muted)
			}
		} else {
			x := line.Cell(2, 0, 11, fl.Label(), c.Muted)
			line.Cell(x, 0, line.W()-x, shown(fl.Saved())+" → "+shown(fl.Value()), c.Text)
		}
		y++
	}
	if len(problems) == 0 {
		y++
		head(0, "", "", "no problems")
	}
}

func shown(v string) string {
	if v == "" {
		return "empty"
	}
	return v
}

// drawAsking is the question before the one step that cannot be taken back:
// it names the target and what goes with it, and wants the name typed.
func (f *form) drawAsking(p kit.Pen) {
	c := look.Of(p)
	name := f.target()
	m := p.Modal(min(p.W(), 50), min(p.H(), 10), "Delete "+name+"?")
	m.Put(0, 0, "Its 7 stages go with it.", c.Text)
	m.Put(0, 1, "1 run is in progress and will be stopped.", c.Text)
	m.Bold(0, 2, "This cannot be taken back.", c.Err)
	m.Put(0, 4, "Type the name to delete it: "+name, c.Muted)
	m.Bold(0, 5, ">", p.Focus())
	f.typed.Draw(m, 2, 5, m.W()-2, true, "")
	switch typed := f.typed.Text(); {
	case typed == name:
		m.Put(0, 7, "✓ the name matches: enter deletes", c.Warn)
	case typed != "":
		m.Put(0, 7, "not the name yet: enter does nothing", c.Muted)
	}
}
