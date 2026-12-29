package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// The Work pages are page designs for Bright itself. They share one look, taken from
// the Tasks page in its lanes layout: full-width one-line rows on shared column edges,
// a project strip at the left, segment bars, and a drawer over the list.

// tone is the palette colour of a project or state name.
func (p pen) tone(name string) vt.Color {
	c := p.pal
	switch name {
	case "violet":
		return c.Violet
	case "emerald":
		return c.Emerald
	case "sky":
		return c.Sky
	case "teal":
		return c.Teal
	case "amber":
		return c.Amber
	case "rose":
		return c.Rose
	case "cyan":
		return c.Cyan
	case "none":
		return c.NoProject
	}
	return c.Muted
}

// column is one column of a list. A width of 0 takes what the others leave.
type column struct {
	id    string
	head  string
	w     int
	need  int // shown only when the list is at least this wide
	right bool
	x     int
}

const colGap = 2

// fitColumns drops the columns that need more room than width and places the rest from x.
func fitColumns(x, width int, cols []column) []column {
	var out []column
	fixed, flex := 0, -1
	for _, c := range cols {
		if c.need > width {
			continue
		}
		if c.w == 0 {
			flex = len(out)
		} else {
			fixed += c.w
		}
		out = append(out, c)
	}
	rest := max(6, width-x-fixed-colGap*max(len(out)-1, 0))
	for i := range out {
		if i == flex {
			out[i].w = rest
		}
		out[i].x = x
		x += out[i].w + colGap
	}
	return out
}

// colOf finds a column by id. A column that is not shown has width 0.
func colOf(cols []column, id string) column {
	for _, c := range cols {
		if c.id == id {
			return c
		}
	}
	return column{}
}

// heads names the columns above a list.
func (p pen) heads(y int, cols []column) {
	for _, c := range cols {
		if c.right {
			p.right(c.x, y, c.w, c.head, p.pal.Muted)
		} else {
			p.cell(c.x, y, c.w, c.head, p.pal.Muted)
		}
	}
}

// row returns list row y ready to draw on: the focus bar at the left edge when focused,
// then the strip in the colour of the row's project.
func (p pen) row(y int, focused bool, strip vt.Color) pen {
	bg := p.bg
	if focused {
		bg = p.focusBg()
	}
	b := p.band(y, bg)
	if focused {
		b.putA(0, 0, "▌", p.focus(), bold)
	}
	if strip != vt.ColorDefault {
		b.putA(1, 0, "▎", strip, bold)
	}
	return b
}

// chips draws a row of filters with their counts and returns the next x. When they do
// not all fit, the row starts late enough to show the chosen one, after a ‹.
func (p pen) chips(x, y int, labels []string, counts []int, at int) int {
	text := func(i int) string { return " " + labels[i] + " " + itoa(counts[i]) + " " }
	first := 0
	for first < at {
		need := x
		for i := first; i <= at; i++ {
			need += sw(text(i)) + 1
		}
		if need <= p.w() {
			break
		}
		first++
	}
	if first > 0 {
		x = p.put(x, y, "‹", p.pal.Muted)
	}
	for i := first; i < len(labels); i++ {
		t := text(i)
		if x+sw(t) > p.w() {
			p.put(p.w()-1, y, "›", p.pal.Muted)
			break
		}
		if i == at {
			x = p.on(p.pal.SurfaceHi).cellA(x, y, sw(t), t, p.pal.Text, bold)
		} else {
			x = p.cell(x, y, sw(t), t, p.pal.TextDim)
		}
		x++
	}
	return x
}

// label draws a small section name.
func (p pen) label(x, y int, s string) int { return p.putA(x, y, s, p.pal.Muted, bold) }

// badge draws a filled word and returns the next x.
func (p pen) badge(x, y int, s string, fg, bg vt.Color) int {
	text := " " + s + " "
	if x+sw(text) > p.w() {
		return x
	}
	return p.on(bg).cellA(x, y, sw(text), text, fg, bold)
}

// drawerPen covers the right w cells of p with a drawer and returns its inside.
func (p pen) drawerPen(w int) pen {
	w = clamp(w, 0, p.w())
	d := p.panel(p.w()-w, 0, w, p.h(), p.pal.Surface)
	d.vrule(0, 0, d.h(), p.pal.Border)
	return d.sub(2, 0, d.w()-3, d.h())
}

// drawerW is how wide a drawer is on a page w cells wide, or 0 when there is no room.
func drawerW(w int) int {
	if w < 44 {
		return 0
	}
	return clamp(w*48/100, 40, 76)
}

// laneBar draws a lanes bar: one segment per state, the same width on every row.
func (p pen) laneBar(x, y, w int, states []string) {
	if w < 1 || len(states) == 0 {
		return
	}
	bar := make([]render.Segment, len(states))
	for i, st := range states {
		switch st {
		case "todo", "planned", "queued":
			bar[i] = render.Segment{Rune: '─', FG: p.pal.Muted}
		default:
			bar[i] = render.Segment{Rune: '━', FG: p.state(st), Attr: bold}
		}
	}
	if x < 0 || y < 0 || y >= p.h() || x >= p.w() {
		return
	}
	w = min(w, p.w()-x)
	fit := render.SegmentsThatFit(w, 3, true)
	if len(bar) > fit {
		fit = max(render.SegmentsThatFit(w-4, 3, true), 0)
		end := p.s.DrawSegmentBar(p.r.X+x, p.r.Y+y, w-4, 3, true, bar[:fit], p.bg) - p.r.X
		p.put(end+1, y, "+"+itoa(len(bar)-fit), p.pal.Muted)
		return
	}
	p.s.DrawSegmentBar(p.r.X+x, p.r.Y+y, w, 3, true, bar, p.bg)
}

// note is a one-line message that fades after a while.
type note struct {
	text  string
	tone  string
	until time.Time
	now   time.Time
	fresh bool
}

func (n *note) say(tone, text string) { n.text, n.tone, n.fresh = text, tone, true }

func (n *note) shown() (string, string) { return n.text, n.tone }

// tick starts the clock of a new message and clears an old one.
func (n *note) tick(now time.Time) bool {
	n.now = now
	if n.fresh {
		n.fresh, n.until = false, now.Add(6*time.Second)
		return false
	}
	if n.text != "" && !n.until.IsZero() && now.After(n.until) {
		n.text = ""
		return true
	}
	return false
}

func (p pen) noteLine(y int, n *note, idle string) {
	text, tone := n.shown()
	if text == "" {
		p.cellA(2, y, p.w()-3, idle, p.pal.Muted, italic)
		return
	}
	x := p.putA(2, y, "● ", p.tone(tone), bold)
	p.cell(x, y, p.w()-x-1, text, p.pal.Text)
}

// wref names a fake record: a worktree, repo, task, lane, pane, project, release,
// review or feature.
type wref struct {
	kind string
	id   string
}

// view is one page in a stack of pages. handle may ask to open a record.
type view interface {
	name() string
	hints() []proto.Hint
	handle(k keymap.Key) (bool, wref)
	tick(now time.Time) bool
	draw(p pen)
}

// pages is a stack of views over one world: enter on a linked record opens its page
// and esc goes back, so the links between records can be walked.
type pages struct {
	w     *world
	stack []view
}

func newPages(w *world, first view) *pages { return &pages{w: w, stack: []view{first}} }

func (s *pages) top() view { return s.stack[len(s.stack)-1] }

func (s *pages) hints() []proto.Hint {
	h := s.top().hints()
	if len(s.stack) > 1 {
		h = append(h, hints("esc", "back to "+s.stack[len(s.stack)-2].name())...)
	}
	return h
}

func (s *pages) handle(k keymap.Key) bool {
	used, open := s.top().handle(k)
	if open.kind != "" {
		if v := viewFor(s.w, open); v != nil {
			// The trail keeps the first page and the last two, so esc is never far from out.
			if len(s.stack) > 2 {
				s.stack = append(s.stack[:1:1], s.stack[len(s.stack)-1])
			}
			s.stack = append(s.stack, v)
		}
		return true
	}
	if !used && k.Name == "esc" && len(s.stack) > 1 {
		s.stack = s.stack[:len(s.stack)-1]
		return true
	}
	return used
}

func (s *pages) tick(now time.Time) bool { return s.top().tick(now) }

func (s *pages) draw(p pen) {
	if len(s.stack) == 1 || p.h() < 8 {
		s.top().draw(p)
		return
	}
	// The trail of pages walked so far.
	x := 2
	for i, v := range s.stack {
		if i > 0 {
			x = p.put(x, 0, " › ", p.c().Muted)
		}
		if i == len(s.stack)-1 {
			x = p.putA(x, 0, v.name(), p.c().Text, bold)
		} else {
			x = p.put(x, 0, v.name(), p.c().TextDim)
		}
	}
	s.top().draw(p.sub(0, 1, p.w(), p.h()-1))
}

// viewFor is the page of a record: a tailored one for worktrees and repos, the
// plain record page for the rest.
func viewFor(w *world, r wref) view {
	switch r.kind {
	case "tree":
		if t := treeOf(w, r.id); t != nil {
			return newTreeShow(w, t)
		}
	case "repo":
		if rp := repoOf(w, r.id); rp != nil {
			return newRepoShow(w, rp)
		}
	case "bindings":
		if t := treeOf(w, r.id); t != nil {
			return newBindings(w, t)
		}
	default:
		return newRecordPage(w, r)
	}
	return nil
}

// listKeys moves a cursor with Bright's keys and reports whether k was one of them.
func listKeys(k keymap.Key, s *sel, n, page int, pendingG *bool) bool {
	wasG := *pendingG
	*pendingG = false
	switch k.Name {
	case "j", "down":
		s.move(1, n)
	case "k", "up":
		s.move(-1, n)
	case "G", "end":
		s.set(n-1, n)
	case "home":
		s.set(0, n)
	case "g":
		if wasG {
			s.set(0, n)
		} else {
			*pendingG = true
		}
	case "ctrl+d", "pgdn":
		s.move(max(page/2, 1), n)
	case "ctrl+u", "pgup":
		s.move(-max(page/2, 1), n)
	default:
		return false
	}
	return true
}

// agoWords is "48m ago", or "just now" for something that happened this minute.
func agoWords(mins int) string {
	if mins <= 0 {
		return "just now"
	}
	return ago(mins) + " ago"
}
