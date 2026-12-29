package act

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/o-term/vt"
)

type session struct{ name, task, state string }

// command is defined once: its key, its palette row and its help line all come
// from here.
type command struct{ key, name, group string }

var commands = []command{
	{"a", "Attach to pane", "Pane"},
	{"s", "Stop or resume", "Pane"},
	{"y", "Copy pane id", "Pane"},
	{"d", "Close pane", "Pane"},
	{"u", "Undo close", "List"},
	{"o", "Sort by name", "List"},
}

// switcher is a plain list with two overlays over it: the palette and the help.
type switcher struct {
	panes   []session
	cur     kit.Cursor
	palette bool
	query   kit.Input
	pick    kit.Cursor
	help    bool
	confirm bool
	closed  [][]session
	toast   kit.Toast
}

// Switcher is the overlay.
func Switcher() proto.Component {
	var panes []session
	for _, a := range sample.Agents() {
		state := a.State
		if state == "needs_input" {
			state = "waiting"
		}
		panes = append(panes, session{a.Name, a.Task, state})
	}
	return kit.New(proto.KindOverlay, "Command palette",
		"Press : and type initials, such as cp; ? lists the same keys.", 40, 12,
		&switcher{panes: panes, query: kit.NewInput("")})
}

// match finds the query in name and returns the matched rune positions. Word
// initials are tried first, so that cp is "Copy pane"; else any subsequence.
func match(query, name string) (at []int, initials, ok bool) {
	want := []rune(strings.ToLower(strings.ReplaceAll(query, " ", "")))
	r := []rune(name)
	for _, initials = range []bool{true, false} {
		at = at[:0]
		for i, x := range r {
			start := i == 0 || r[i-1] == ' '
			if len(at) < len(want) && (start || !initials) && unicode.ToLower(x) == want[len(at)] {
				at = append(at, i)
			}
		}
		if len(at) == len(want) {
			return at, initials, true
		}
	}
	return nil, false, false
}

// usable reports whether the command of a key does something now.
func (s *switcher) usable(key string) bool {
	switch key {
	case "u":
		return len(s.closed) > 0
	case "o":
		return len(s.panes) > 1
	}
	return len(s.panes) > 0
}

func (s *switcher) found() []command {
	var first, rest []command
	for _, c := range commands {
		_, initials, ok := match(s.query.Text(), c.name)
		switch {
		case !ok || !s.usable(c.key):
		case initials:
			first = append(first, c)
		default:
			rest = append(rest, c)
		}
	}
	return append(first, rest...)
}

func (s *switcher) Hints() []proto.Hint {
	switch {
	case s.help:
		return kit.Hints("esc/?", "close help")
	case s.confirm:
		return kit.Hints("y", "close pane", "n/esc", "keep")
	case s.palette:
		return kit.Hints("type", "find", "up/down", "move", "enter", "run", "esc", "close")
	}
	h := kit.Hints(":", "commands")
	if len(s.panes) > 0 {
		h = append(h, kit.Hints("j/k", "move", "a", "attach", "d", "close")...)
	}
	if len(s.closed) > 0 {
		h = append(h, kit.Hints("u", "undo")...)
	}
	return append(h, kit.Hints("?", "help")...)
}

func (s *switcher) run(key string) {
	if !s.usable(key) {
		return
	}
	at := 0
	if len(s.panes) > 0 {
		at = s.cur.At(len(s.panes))
	}
	switch key {
	case "a":
		s.toast.OK("attached to " + s.panes[at].name)
	case "s":
		x := &s.panes[at]
		if x.state == "idle" {
			x.state = "working"
			s.toast.OK("resumed " + x.name)
		} else {
			x.state = "idle"
			s.toast.OK("stopped " + x.name)
		}
	case "y":
		s.toast.OK("copied " + s.panes[at].name)
	case "d":
		s.confirm = true
	case "u":
		n := len(s.closed) - 1
		s.panes, s.closed = s.closed[n], s.closed[:n]
		s.toast.OK("pane is back")
	case "o":
		name := s.panes[at].name
		slices.SortFunc(s.panes, func(a, b session) int { return strings.Compare(a.name, b.name) })
		s.cur.Set(slices.IndexFunc(s.panes, func(x session) bool { return x.name == name }))
		s.toast.OK("sorted by name")
	}
}

func (s *switcher) Handle(k keymap.Key) bool {
	switch {
	case s.help:
		if k.Name == "esc" || k.Name == "?" || k.Name == "q" {
			s.help = false
		}
	case s.confirm:
		if k.Name == "y" {
			at := s.cur.At(len(s.panes))
			s.closed = append(s.closed, slices.Clone(s.panes))
			s.toast.OK("closed " + s.panes[at].name + " · u undoes")
			s.panes = slices.Delete(s.panes, at, at+1)
		}
		s.confirm = false
	case s.palette:
		found := s.found()
		switch k.Name {
		case "esc":
			s.palette = false
		case "enter":
			if len(found) > 0 {
				s.palette = false
				s.run(found[s.pick.At(len(found))].key)
			}
		case "up", "down":
			s.pick.Key(k, len(found))
		default:
			if s.query.Key(k) {
				s.pick.Set(0)
			}
		}
	case k.Name == ":" || k.Name == "ctrl+p":
		s.palette = true
		s.query.Clear()
		s.pick.Set(0)
	case k.Name == "?":
		s.help = true
	case s.cur.Key(k, len(s.panes)):
	case slices.ContainsFunc(commands, func(c command) bool { return c.key == k.Name }):
		s.run(k.Name)
	default:
		return false
	}
	return true
}

func (s *switcher) Tick(now time.Time) bool { return s.toast.Tick(now) }

func (s *switcher) Draw(p kit.Pen) {
	c := p.Pal()
	over := s.palette || s.help
	p.Bold(1, 0, "Panes", c.Text)
	n := strconv.Itoa(len(s.panes)) + " open"
	p.Right(p.W()-kit.Width(n)-1, 0, kit.Width(n), n, c.TextDim)
	if len(s.panes) == 0 {
		p.Put(1, 2, "No open panes. u brings one back.", c.TextDim)
	}
	list := p.Sub(0, 2, min(p.W(), 60), p.H()-3)
	from, to := s.cur.Window(len(s.panes), list.H())
	for y, x := range s.panes[from:to] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == s.cur.At(len(s.panes)) {
			row = list.Select(y, !over)
		}
		word, fg := kit.Word(p, x.state)
		row.Cell(2, 0, 16, x.name, c.Text)
		row.Cell(19, 0, 6, x.task, c.TextDim)
		row.Cell(26, 0, 10, word, fg)
	}
	if s.confirm {
		x := p.Bold(1, p.H()-1, "Close "+s.panes[s.cur.At(len(s.panes))].name+"? ", c.Amber)
		p.Put(x, p.H()-1, "[y/N]", c.Text)
	} else {
		s.toast.Draw(p, 1, p.H()-1, p.W()-2)
	}
	switch {
	case s.palette:
		s.drawPalette(p)
	case s.help:
		s.drawHelp(p)
	}
}

func (s *switcher) drawPalette(p kit.Pen) {
	c := p.Pal()
	in := p.Modal(min(p.W()-4, 56), len(commands)+4, "Commands")
	in.Bold(0, 0, ":", p.Focus())
	s.query.Draw(in, 2, 0, in.W()-2, true, "type to find")
	found := s.found()
	if len(found) == 0 {
		in.Put(0, 2, "No command matches. Shorten it.", c.TextDim)
		return
	}
	from, to := s.pick.Window(len(found), in.H()-2)
	for y, cmd := range found[from:to] {
		row := in.Sub(0, y+2, in.W(), 1)
		if from+y == s.pick.At(len(found)) {
			row = in.Select(y+2, true)
		}
		row.Put(1, 0, cmd.name, c.Text)
		name := []rune(cmd.name)
		hit, _, _ := match(s.query.Text(), cmd.name)
		for _, i := range hit {
			row.Attr(1+kit.Width(string(name[:i])), 0, string(name[i]), c.Accent, vt.AttrUnderline|vt.AttrBold)
		}
		row.Right(row.W()-4, 0, 3, cmd.key, c.TextDim)
	}
}

func (s *switcher) drawHelp(p kit.Pen) {
	c := p.Pal()
	in := p.Modal(min(p.W()-4, 46), len(commands)+5, "Keys")
	y, group := 0, ""
	for _, cmd := range commands {
		if cmd.group != group {
			group = cmd.group
			in.Bold(0, y, group, c.Text)
			y++
		}
		in.Put(2, y, cmd.key, c.Accent)
		in.Put(8, y, cmd.name, c.TextDim)
		y++
	}
	in.Put(2, y, ":", c.Accent)
	in.Put(8, y, "All commands", c.TextDim)
}
