package opus

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type stat struct {
	name  string
	value string
	note  string
	good  bool
	rows  [][3]string // name, state, detail
}

type happening struct {
	mark string
	text string
	when string
}

// overview is a product home screen: navigation, four figures and recent activity.
type overview struct {
	sections []string
	stats    []stat
	feed     []happening
	nav      cursor
	card     cursor
	side     bool // the sidebar has focus
	hidden   bool
	opened   bool
	row      cursor
	loading  int
	github   string // "failed", "retrying", "ok"
	retry    int
	frame    int
	synced   int
	clock    clock
	notice   toast
}

func newOverview() proto.Component {
	return newComponent(proto.KindPage, "Home",
		"A calm home screen: four figures, recent activity and one source that failed. Open a figure, refresh, or retry GitHub with t.",
		&overview{github: "failed", sections: []string{"Home", "Agents", "Tasks", "Pipelines", "Questions", "Schedules", "Settings"},
			stats: []stat{
				{"Agents working", "3", "of 5 open", true, [][3]string{{"1 claude", "running", "Keep needs_input after a turn"}, {"6 claude", "running", "Label new issues"}, {"7 gemini", "running", "Review #222"}, {"4 codex", "waiting", "Rebase the scheduler branch"}, {"8 omp", "idle", "No task"}}},
				{"Waiting for you", "2", "oldest 1h", false, [][3]string{{"4 codex", "1h", "Which branch should I rebase onto?"}, {"5 claude", "12m", "Keep the two files in pr-214?"}}},
				{"Tasks done today", "14", "6 more than Friday", true, [][3]string{{"Label new issues", "14:31", "1 claude"}, {"Token tracking per turn", "13:50", "5 claude"}, {"Fix the socket test", "11:18", "4 codex"}}},
				{"Spent today", "$3.92", "of $10.00", true, [][3]string{{"claude", "$2.31", "3 agents"}, {"codex", "$1.40", "1 agent"}, {"gemini", "$0.21", "1 agent"}}},
			}, feed: []happening{
				{"?", "4 codex asked which branch to rebase onto", "1h"},
				{"✓", "nightly-triage labelled 41 of 50 issues", "2h"},
				{"✓", "5 claude opened #222 Keep a waiting question", "2h"},
				{"✗", "docs-refresh failed at step 1 of 4", "3h"},
				{"✓", "worktree-cleanup removed 3 worktrees", "5h"},
				{"✓", "1 claude finished Token tracking per turn", "6h"},
			}})
}

func (o *overview) hints() []proto.Hint {
	if o.opened {
		return keys("j/k", "move", "esc", "back")
	}
	out := keys("tab", "sidebar")
	if o.side {
		out = keys("j/k", "choose", "enter", "go", "tab", "content")
	} else if o.nav.at() == 0 {
		out = append(out, keys("h/l", "figure", "enter", "open")...)
	}
	if o.github == "failed" {
		out = append(out, keys("t", "retry GitHub")...)
	}
	out = append(out, keys("r", "refresh", "b", "hide sidebar")...)
	if o.nav.at() != 0 && !o.side {
		out = append(out, keys("esc", "home")...)
	}
	return out
}

func (o *overview) handle(k keymap.Key) bool {
	if o.opened {
		if k.Name == "esc" || k.Name == "enter" {
			o.opened = false
			return true
		}
		return o.row.move(k, len(o.stats[o.card.at()].rows))
	}
	if o.side && o.nav.move(k, len(o.sections)) {
		return true
	}
	switch k.Name {
	case "tab", "backtab":
		o.side = !o.side && !o.hidden
	case "b":
		o.hidden = !o.hidden
		o.side = false
	case "r":
		o.loading = 18
	case "t":
		if o.github == "failed" {
			o.github, o.retry = "retrying", 16
		}
	case "right", "l":
		o.card.set(min(o.card.at()+1, len(o.stats)-1))
	case "left", "h":
		o.card.set(o.card.at() - 1)
	case "enter":
		if o.side {
			o.side = false
		} else if o.nav.at() == 0 {
			o.opened = true
			o.row.set(0)
		}
	case "esc":
		if !o.side && o.nav.at() == 0 {
			return false
		}
		if o.side {
			o.side = false
		} else {
			o.nav.set(0)
		}
	default:
		return false
	}
	return true
}

func (o *overview) tick(now time.Time) bool {
	n := o.clock.steps(now, 80*time.Millisecond)
	if n == 0 {
		return false
	}
	changed := o.notice.step(n)
	if o.loading > 0 {
		o.loading = max(o.loading-n, 0)
		if o.loading == 0 {
			o.notice.show("✓ Up to date", 30)
		}
		changed = true
	}
	if o.retry > 0 {
		if o.retry = max(o.retry-n, 0); o.retry == 0 {
			o.github = "ok"
			o.notice.show("✓ GitHub is back", 30)
		}
		changed = true
	}
	if changed {
		o.frame += n
	}
	return changed
}

func (o *overview) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 14, p) {
		return
	}
	state := []span{tx("● ", p.Emerald), tx("Connected", p.TextDim)}
	switch {
	case o.loading > 0:
		state = []span{tx(spinner(o.frame)+" ", p.Blue), tx("Refreshing", p.TextDim)}
	case o.notice.text() != "":
		state = []span{tx(o.notice.text(), p.Emerald)}
	case o.github == "failed":
		state = []span{tx("! ", p.Amber), tx("GitHub failed", p.TextDim)}
	}
	title := []span{bo("bright", p.Text), tx("  ›  ", p.Muted), tx(o.sections[o.nav.at()], p.TextDim)}
	if o.opened {
		title = append(title, tx("  ›  ", p.Muted), tx(o.stats[o.card.at()].name, p.TextDim))
	}
	body := screenFrame(c, title, "Mon 21 Dec", state, nil, o.hints(), p)
	if !o.hidden && (c.w() >= 76 || o.side) {
		o.drawNav(body.sub(0, 0, 18, body.h()), p)
		body = body.sub(22, 0, body.w()-22, body.h())
	}
	switch {
	case o.opened:
		o.drawRows(body, p)
	case o.nav.at() != 0:
		name := o.sections[o.nav.at()]
		blank(body, name, "This template has only a home screen. Esc returns to it.", p)
	default:
		o.drawHome(body, p)
	}
}

func (o *overview) drawNav(c canvas, p render.Palette) {
	y := 0
	for i, name := range o.sections {
		if i == 1 || i == 5 {
			y++
			c.text(0, y, map[int]string{1: "WORK", 5: "SYSTEM"}[i], p.Muted)
			y++
		}
		fg, mark := p.TextDim, " "
		if i == o.nav.at() {
			fg, mark = p.Text, "▸"
			bg := p.SurfaceHi
			if o.side {
				bg = p.FocusBg
			}
			c.wash(0, y, c.w(), 1, bg)
		}
		c.text(1, y, mark, p.Blue)
		c.put(3, y, c.w()-3, name, fg, boldIf(i == o.nav.at()))
		y++
	}
}

func (o *overview) drawHome(c canvas, p render.Palette) {
	cols := 4
	if c.w() < 84 {
		cols = 2
	}
	h := 7
	if c.h() < 24 && cols == 2 {
		cols, h = 4, 5
	}
	gap := 2
	w := (c.w() - gap*(cols-1)) / cols
	for i, s := range o.stats {
		card := c.sub(i%cols*(w+gap), i/cols*(h+1), w, h)
		here := i == o.card.at() && !o.side
		card.fill(p.Surface)
		if here {
			card.fill(p.SurfaceHi)
			card.vline(0, 0, h, '▌', p.Focus)
		}
		if width(s.name) > w-3 {
			s.name = strings.Fields(s.name)[0]
		}
		card.put(2, 1, w-3, s.name, p.TextDim, 0)
		if o.loading > 0 {
			card.text(2, 2, "░░░░░░", p.Muted)
			continue
		}
		fg := vt.Color(p.Text)
		if !s.good {
			fg = p.Amber
		}
		if h < 7 || w < 18 {
			card.bold(2, 2, s.value, fg)
		} else {
			bigDigits(card, 2, 2, s.value, fg)
		}
		card.put(2, h-2, w-3, s.note, p.Muted, 0)
	}
	y := (len(o.stats)+cols-1)/cols*(h+1) + 1
	low := c.sub(0, y, c.w(), c.h()-y)
	if c.w() >= 76 {
		half := low.w()*62/100 - 2
		o.drawFeed(low.sub(0, 0, half, low.h()), p)
		o.drawSources(low.sub(half+4, 0, low.w()-half-4, low.h()), p)
		return
	}
	o.drawFeed(low, p)
}

func (o *overview) drawFeed(c canvas, p render.Palette) {
	c.bold(0, 0, "Recent activity", p.Text)
	for i, e := range o.feed {
		fg := p.Emerald
		if e.mark == "✗" {
			fg = p.Rose
		} else if e.mark == "?" {
			fg = p.Amber
		}
		c.text(0, 2+i, e.mark, fg)
		c.put(2, 2+i, c.w()-7, e.text, p.TextDim, 0)
		c.right(c.w(), 2+i, tx(e.when, p.Muted))
	}
}

func (o *overview) drawSources(c canvas, p render.Palette) {
	c.bold(0, 0, "Sources", p.Text)
	c.spans(0, 2, c.w(), tx("● ", p.Emerald), tx("Agents", p.TextDim))
	c.spans(0, 3, c.w(), tx("● ", p.Emerald), tx("Pipelines", p.TextDim))
	switch o.github {
	case "failed":
		c.spans(0, 4, c.w(), tx("✗ ", p.Rose), tx("GitHub", p.Text))
		for i, l := range wrap("Pull requests may be 20 minutes old. The token expired.", c.w()-2) {
			c.text(2, 5+i, l, p.Muted)
		}
	case "retrying":
		c.spans(0, 4, c.w(), tx(spinner(o.frame)+" ", p.Blue), tx("GitHub", p.TextDim), tx("  trying again", p.Muted))
	default:
		c.spans(0, 4, c.w(), tx("● ", p.Emerald), tx("GitHub", p.TextDim))
	}
}

func (o *overview) drawRows(c canvas, p render.Palette) {
	s := o.stats[o.card.at()]
	bigDigits(c, 0, 0, s.value, p.Text)
	c.text(0, 4, s.name+", "+s.note, p.TextDim)
	nameW := 0
	for _, r := range s.rows {
		nameW = max(nameW, width(r[0]))
	}
	for i, r := range s.rows {
		row := c.sub(0, 6+i, min(c.w(), 76), 1)
		if i == o.row.at() {
			row.fill(p.FocusBg)
			row.cell(0, 0, '▸', p.Focus, 0)
		}
		row.put(2, 0, nameW, r[0], p.Text, 0)
		row.put(nameW+4, 0, 9, r[1], p.TextDim, 0)
		row.put(nameW+14, 0, row.w()-nameW-15, r[2], p.TextDim, 0)
	}
	c.text(0, 7+len(s.rows), fmt.Sprintf("%d of %d", o.row.at()+1, len(s.rows)), p.Muted)
}
