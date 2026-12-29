package entry

import (
	"strings"

	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

// spec is what a field shows around its control.
type spec struct {
	label, note, help string
	rows              int
}

var specs = [fieldCount]spec{
	fTitle:   {"Title", "*", "What should be true when this is done?", 4},
	fProject: {"Project", "", "enter opens the list", 4},
	fPrio:    {"Priority", "", "", 4},
	fOwner:   {"Owner", "(optional)", "The agent that takes it, such as daemon-mux", 4},
	fLane:    {"Lane", "", "", 2},
}

func (v *view) Draw(p kit.Pen) {
	body := ui.Shell(p, "New task", v.id(), v.status(), &v.toast)
	form := body
	if body.W() >= 104 {
		form = body.Sub(0, 0, 62, body.H())
		v.preview(body.Sub(68, 0, body.W()-68, body.H()))
	}
	// Scroll by whole fields, only as far as the focused one needs.
	top, y := 0, 0
	for i := 0; i < v.focus; i++ {
		y += specs[i].rows
	}
	if end := y + specs[v.focus].rows; end > form.H() {
		top = min(end-form.H(), y)
	}
	var menuAt int
	y = -top
	for i := range specs {
		if y >= 0 && y < form.H() {
			v.field(form.Sub(0, y, form.W(), specs[i].rows), i)
		}
		if i == fProject {
			menuAt = y + 2
		}
		y += specs[i].rows
	}
	if v.menu {
		v.drawMenu(form, menuAt)
	}
	if v.asking {
		v.ask(p)
	}
}

func (v *view) field(p kit.Pen, i int) {
	c := p.Pal()
	s := specs[i]
	on := i == v.focus && !v.asking && v.saving == 0
	label, ink := c.TextDim, c.Text
	if v.saving > 0 {
		ink = c.Muted // fields are switched off while the save runs
	}
	if on {
		p.Put(0, 0, "▸", p.Focus())
		label = c.Text
	}
	x := p.Attr(2, 0, s.label, label, vt.AttrBold)
	p.Put(x+1, 0, s.note, c.Muted)
	w := min(p.W()-2, 56)
	box := p.Sub(2, 1, w, 1)
	switch i {
	case fTitle, fOwner:
		in, hint := v.title, "Short and concrete"
		if i == fOwner {
			in, hint = v.owner, "nobody"
		}
		box = p.Block(2, 1, w, 1, c.SurfaceHi)
		if v.saving > 0 {
			box.Cell(1, 0, w-2, in.Text(), ink)
		} else {
			in.Draw(box, 1, 0, w-2, on, hint)
		}
	case fProject:
		box = p.Block(2, 1, w, 1, c.SurfaceHi)
		box.Cell(1, 0, w-4, projects[v.project], ink)
		box.Put(w-2, 0, "▾", c.TextDim)
	case fPrio:
		x := 0
		for j, name := range prios {
			mark, fg := "○ ", c.TextDim
			if j == v.prio {
				mark, fg = "● ", ink
			}
			x = box.Put(x, 0, mark+name, fg) + 4
		}
		s.help = prios[v.prio] + ": " + prioHelp[v.prio]
	case fLane:
		mark := "[ ]"
		if v.lane {
			mark = "[x]"
		}
		x := box.Put(0, 0, mark, ink)
		box.Put(x+1, 0, "Start a lane for it now", ink)
		return
	}
	if v.errs[i] != "" {
		p.Cell(2, 2, p.W()-2, "✗ "+v.errs[i], c.Rose)
		return
	}
	p.Cell(2, 2, p.W()-2, s.help, c.Muted)
}

// drawMenu opens the list under its field, or above it when there is no room below.
func (v *view) drawMenu(p kit.Pen, y int) {
	c := p.Pal()
	n := len(projects)
	if y+n > p.H() {
		y = max(y-n-1, 0)
	}
	m := p.Block(2, y, min(p.W()-2, 56), n, c.Surface)
	for i, name := range projects {
		line, ly := m, i
		if i == v.pick {
			line, ly = m.Select(i, true), 0
		}
		mark := "  "
		if i == v.project {
			mark = "✓ "
		}
		line.Put(1, ly, mark+name, c.Text)
	}
}

// preview is the extra panel of wide windows: the record as it would be saved.
func (v *view) preview(p kit.Pen) {
	c := p.Pal()
	p.Put(0, 0, "WILL BE SAVED AS", c.TextDim)
	title, owner, lane := strings.TrimSpace(v.title.Text()), strings.TrimSpace(v.owner.Text()), "none"
	if title == "" {
		title = "untitled"
	}
	if owner == "" {
		owner = "nobody"
	}
	if v.lane {
		lane = "starts at once"
	}
	for i, kv := range [][2]string{{"ID", v.id()}, {"Title", title}, {"Status", "open"}, {"Project", projects[v.project]},
		{"Prio", prios[v.prio]}, {"Owner", owner}, {"Lane", lane}} {
		p.Put(0, 2+i, kv[0], c.Muted)
		p.Cell(9, 2+i, p.W()-9, kv[1], c.Text)
	}
}

// ask is the question before unsaved work is lost. Keeping it is the safe default.
func (v *view) ask(p kit.Pen) {
	c := p.Pal()
	m := p.Modal(min(46, p.W()-2), 8, "Unsaved changes")
	m.Put(0, 1, "You changed "+ui.Plural(v.changed(), "field")+".", c.Text)
	m.Put(0, 2, "Leaving now drops them.", c.TextDim)
	x := m.Attr(0, 4, " Keep editing ", p.Focus(), vt.AttrReverse|vt.AttrBold)
	m.Put(x+2, 4, "c / enter", c.TextDim)
	x = m.Put(1, 5, "Discard", c.Rose)
	m.Put(max(x, 14)+2, 5, "d / esc", c.TextDim)
}
