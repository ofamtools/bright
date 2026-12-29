package fable

import (
	"ofam.dev/mabuchii/internal/keymap"
)

// The sandbox of a review entry: a small Tasks list in the lanes layout that takes the
// keys a reviewer is asked to press, so a change can be tried without leaving the entry.

type miniTask struct {
	title   string
	project string
	depth   int
	done    bool
	today   bool
}

type sandbox struct {
	preset string
	rows   []miniTask
	sel    sel
	drawer bool
	wide   int // steps the drawer was widened by
	added  int
	said   string
}

func newSandbox(preset string) *sandbox {
	s := &sandbox{preset: preset, rows: []miniTask{
		{title: "Tasks page: lanes layout", project: "Bright"},
		{title: "Column edges shared by every row", project: "Bright", depth: 1, done: true},
		{title: "Drawer over the list", project: "Bright", depth: 1},
		{title: "Pane colours follow the project", project: "Bright"},
		{title: "Spike: ascii dag of lanes"},
		{title: "Drawer trait in ochazuke", project: "Ochazuke"},
	}}
	if preset == "noproject" {
		s.sel.set(3, len(s.rows))
	}
	return s
}

func (s *sandbox) empty() bool { return s.preset == "" }

// parent is the index of the top-level task above row i, or i itself.
func (s *sandbox) parent(i int) int {
	for ; i > 0 && s.rows[i].depth > 0; i-- {
	}
	return i
}

// onToday is whether row i is on Today, and whether only through its parent.
func (s *sandbox) onToday(i int) (on, inherited bool) {
	if s.rows[i].today {
		return true, false
	}
	p := s.parent(i)
	return p != i && s.rows[p].today, true
}

// handle takes a key of the Tasks page. esc is only used while the drawer is open.
func (s *sandbox) handle(k keymap.Key) bool {
	if s.empty() {
		return false
	}
	i := s.sel.at()
	s.said = ""
	switch k.Name {
	case "j", "down":
		s.sel.move(1, len(s.rows))
	case "k", "up":
		s.sel.move(-1, len(s.rows))
	case "enter":
		s.drawer = true
		s.said = "The drawer is open over the list"
	case "esc":
		if !s.drawer {
			return false
		}
		s.drawer = false
		s.said = "The drawer is closed"
	case "+", "=":
		if s.drawer && s.wide < 2 {
			s.wide++
		}
		s.said = "Drawer width " + itoa(50+10*s.wide) + "%"
	case "-":
		if s.drawer && s.wide > -1 {
			s.wide--
		}
		s.said = "Drawer width " + itoa(50+10*s.wide) + "%"
	case "t":
		if _, inherited := s.onToday(i); inherited && s.rows[s.parent(i)].today {
			s.said = "On Today through its parent: " + s.rows[s.parent(i)].title
			break
		}
		s.rows[i].today = !s.rows[i].today
		s.said = onOff(s.rows[i].today, "On Today", "Off Today")
	case "o":
		s.added++
		at := i + 1
		for at < len(s.rows) && s.rows[at].depth > s.rows[i].depth {
			at++
		}
		row := miniTask{title: "New task " + itoa(s.added), project: s.rows[i].project, depth: s.rows[i].depth, today: true}
		s.rows = append(s.rows[:at], append([]miniTask{row}, s.rows[at:]...)...)
		s.sel.set(at, len(s.rows))
		s.said = "Created on Today"
	case "p":
		next := map[string]string{"": "Bright", "Bright": "Ochazuke", "Ochazuke": "Hub", "Hub": ""}
		s.rows[i].project = next[s.rows[i].project]
		s.said = "Project: " + onOff(s.rows[i].project != "", s.rows[i].project, "none")
	case "space":
		s.rows[i].done = !s.rows[i].done
		s.said = onOff(s.rows[i].done, "Done", "Not done")
	default:
		return false
	}
	return true
}

func (s *sandbox) draw(p pen, w *world, focused bool) {
	c := p.c()
	if s.empty() {
		for i, l := range wrap("This change has no keys to try here. Check it in the record named under LINKED, then give your verdict.", p.w()-2) {
			p.cellA(1, 1+i, p.w()-2, l, c.Muted, italic)
		}
		return
	}
	projW := 0
	if p.w() >= 46 {
		projW = 11
	}
	doneW := 4
	p.cell(5, 0, p.w()-6, "TASK", c.Muted)
	if projW > 0 {
		p.cell(p.w()-doneW-projW-2, 0, projW, "PROJECT", c.Muted)
	}
	p.right(p.w()-doneW-1, 0, doneW, "DONE", c.Muted)
	list := p.sub(0, 1, p.w(), p.h()-2)
	from, to := s.sel.window(len(s.rows), list.h())
	for i := from; i < to; i++ {
		t := s.rows[i]
		strip := list.tone(projectTone(w, t.project))
		r := list.row(i-from, focused && i == s.sel.at(), strip)
		if !focused && i == s.sel.at() {
			r = list.band(i-from, c.SurfaceHi)
			r.putA(1, 0, "▎", strip, bold)
		}
		x := 3 + 2*t.depth
		if on, inherited := s.onToday(i); on {
			fg := c.Amber
			if inherited {
				fg = mix(c.Amber, c.Bg, 0.55)
			}
			r.put(x, 0, "☀", fg)
		}
		x += 2
		glyph, fg := "○", c.Text
		if t.done {
			glyph, fg = "✔", c.Muted
		}
		x = r.put(x, 0, glyph+" ", r.state(onOff(t.done, "done", "open")))
		end := p.w() - doneW - 2
		if projW > 0 {
			end -= projW + 2
			if t.project == "" {
				r.badge(end+2, 0, "NO PROJECT", c.Bg, c.NoProject)
			} else {
				r.cell(end+2, 0, projW, t.project, strip)
			}
		}
		r.cell(x, 0, end-x, t.title, fg)
		if t.depth == 0 {
			total, done := 0, 0
			for j := i + 1; j < len(s.rows) && s.rows[j].depth > 0; j++ {
				total++
				if s.rows[j].done {
					done++
				}
			}
			if total > 0 {
				fg := c.TextDim
				if done == total {
					fg = c.Emerald
				}
				r.right(p.w()-doneW-1, 0, doneW, itoa(done)+"/"+itoa(total), fg)
			}
		}
	}
	if s.drawer && list.w() >= 30 {
		dw := clamp(list.w()*(50+10*s.wide)/100, 16, list.w()-8)
		d := list.panel(list.w()-dw, 0, dw, list.h(), c.SurfaceHi)
		d.vrule(0, 0, d.h(), c.Border)
		t := s.rows[s.sel.at()]
		in := d.sub(2, 0, d.w()-3, d.h())
		in.cellA(0, 0, in.w(), t.title, c.Text, bold)
		x := in.badge(0, 1, onOff(t.done, "done", "todo"), c.Bg, in.state(onOff(t.done, "done", "open"))) + 1
		if t.project == "" {
			in.badge(x, 1, "NO PROJECT", c.Bg, c.NoProject)
		} else {
			in.put(x, 1, "◆ "+t.project, in.tone(projectTone(w, t.project)))
		}
		in.cell(0, 3, in.w(), "Thread · Lanes · Panes", c.TextDim)
		in.cell(0, 4, in.w(), "- + width "+itoa(50+10*s.wide)+"% · esc close", c.Muted)
	}
	if s.said != "" {
		p.cell(1, p.h()-1, p.w()-2, "● "+s.said, c.TextDim)
	}
}
