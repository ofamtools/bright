package opus

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// gap is one blank in the sentence. A gap with choices is filled by name.
type gap struct {
	before  string
	hint    string
	value   string
	choices []menuItem
	money   bool
	must    bool
}

// sentence is a form you read: one paragraph with gaps, and what it will do beside it.
type sentence struct {
	web    map[string]thing
	gaps   []gap
	at     int
	entry  input
	typing bool
	hit    cursor
	flawed bool
	sent   int // steps since it was sent, 0 before
	frame  int
	clock  clock
}

func newSentence() proto.Component {
	return newComponent(proto.KindForm, "Ask for work in a sentence",
		"A form that reads as one sentence. Move between the gaps, type to fill one, and watch the plan beside it change. Enter on the last gap sends it.",
		(&sentence{web: workWeb(), entry: newInput("")}).fresh())
}

func plain(group string, labels ...string) []menuItem {
	var out []menuItem
	for _, l := range labels {
		out = append(out, menuItem{id: l, group: group, label: l})
	}
	return out
}

func (s *sentence) fresh() *sentence {
	s.gaps = []gap{
		{before: "Ask", hint: "who", value: "claude", must: true, choices: plain("agent", "claude", "codex", "gemini", "omp")},
		{before: "to", hint: "do what", must: true},
		{before: "as part of", hint: "which work", choices: byTitle(s.web, "project", "task")},
		{before: ". Start", hint: "when", value: "now", must: true, choices: plain("time", "now", "tonight at 02:00", "tomorrow at 9:00", "when the tests pass", "when #222 merges")},
		{before: ", spend at most", hint: "how much", value: "$2.00", money: true, must: true},
		{before: ", and tell", hint: "whom", value: "me", choices: plain("tell", "me", "nobody", "the team channel")},
		{before: "when it", hint: "what happens", value: "is done", choices: plain("moment", "is done", "has a question", "opens a pull request", "costs more than half")},
	}
	s.at, s.sent, s.flawed = 1, 0, false
	return s
}

func (s *sentence) options() []menuHit {
	var out []menuHit
	for _, it := range s.gaps[s.at].choices {
		if hits, score, ok := fuzzy(s.entry.value(), it.label); ok {
			out = append(out, menuHit{it, hits, score})
		}
	}
	slices.SortStableFunc(out, func(a, b menuHit) int { return b.score - a.score })
	return out
}

func (s *sentence) missing() int {
	return slices.IndexFunc(s.gaps, func(g gap) bool { return g.must && g.value == "" })
}

func (s *sentence) hints() []proto.Hint {
	switch {
	case s.sent > 0:
		return keys("n", "ask for something else", "u", "take it back")
	case s.typing && s.gaps[s.at].choices != nil:
		return keys("type", "name it", "up/down", "move", "enter", "use it", "esc", "leave it")
	case s.typing:
		return keys("type", "fill it", "enter", "use it", "esc", "leave it")
	}
	out := keys("tab", "next gap", "type", "fill it", "backspace", "empty it")
	if s.missing() < 0 {
		out = append(out, keys("enter", "send it")...)
	} else {
		out = append(out, keys("enter", "first empty gap")...)
	}
	return out
}

func (s *sentence) handle(k keymap.Key) bool {
	if s.sent > 0 {
		switch k.Name {
		case "n":
			s.fresh()
		case "u":
			s.sent = 0
		default:
			return false
		}
		return true
	}
	if s.typing {
		return s.fill(k)
	}
	switch k.Name {
	case "tab", "right", "down":
		s.at = (s.at + 1) % len(s.gaps)
	case "backtab", "left", "up":
		s.at = (s.at + len(s.gaps) - 1) % len(s.gaps)
	case "enter":
		if i := s.missing(); i >= 0 {
			s.at, s.flawed = i, true
			return true
		}
		s.sent = 1
	case "backspace":
		s.gaps[s.at].value = ""
	case "esc":
		return false
	default:
		if k.Rune < ' ' || k.Name != string(k.Rune) && k.Name != "space" {
			return false
		}
		s.typing = true
		s.entry.set("")
		s.hit.set(0)
		return s.entry.handle(k)
	}
	return true
}

func (s *sentence) fill(k keymap.Key) bool {
	g := &s.gaps[s.at]
	list := s.options()
	s.hit.clamp(len(list))
	switch {
	case k.Name == "esc":
		s.typing = false
	case k.Name == "enter" || k.Name == "tab":
		v := strings.TrimSpace(s.entry.value())
		switch {
		case g.choices != nil && len(list) > 0:
			v = list[s.hit.at()].item.label
		case g.choices != nil:
			return true
		case g.money:
			n, err := strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64)
			if err != nil || n <= 0 {
				return true
			}
			v = fmt.Sprintf("$%.2f", n)
		}
		g.value, s.typing, s.flawed = v, false, false
		s.at = min(s.at+1, len(s.gaps)-1)
	case s.hit.arrows(k, len(list)):
	default:
		s.hit.set(0)
		return s.entry.handle(k)
	}
	return true
}

func (s *sentence) tick(now time.Time) bool {
	n := s.clock.steps(now, 80*time.Millisecond)
	if n == 0 || s.sent == 0 || s.sent > 60 {
		return false
	}
	s.sent += n
	s.frame += n
	return true
}

func (s *sentence) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 14, p) {
		return
	}
	if s.sent > 0 {
		s.drawSent(c, p)
		foot(c, s.hints(), p)
		return
	}
	top := 1
	if c.h() >= 28 {
		top = 3
	}
	w := c.w() - 8
	side := c.w() >= 96
	if side {
		w = c.w()*60/100 - 6
	}
	area := c.sub(4, top, w, c.h()-top-2)
	x, y := s.drawText(area, p)
	if s.typing {
		s.drawChoices(area, x, y+1, p)
	} else if s.flawed {
		area.put(x, y+1, area.w()-x, "This gap needs a word", p.Rose, 0)
	}
	if side {
		s.drawPlan(c.sub(c.w()*60/100+2, 0, c.w()-c.w()*60/100-2, c.h()-1), p)
	} else if !s.typing && c.h() >= 22 {
		s.drawPlan(c.sub(0, c.h()-9, c.w(), 7), p)
	}
	foot(c, s.hints(), p)
}

// drawText sets the sentence with a blank row between lines, and returns where the focused gap is.
func (s *sentence) drawText(c canvas, p render.Palette) (fx, fy int) {
	x, y := 0, 0
	word := func(fg vt.Color, attr vt.Attr, words ...string) {
		for _, w := range words {
			lead := 1
			if x == 0 || w == "." || w == "," {
				lead = 0
			}
			if x+lead+width(w) > c.w() {
				x, y, lead = 0, y+2, 0
			}
			x = c.put(x+lead, y, c.w(), w, fg, attr)
		}
	}
	for i, g := range s.gaps {
		lead := strings.Replace(strings.Replace(g.before, ". ", " . ", 1), ", ", " , ", 1)
		word(p.TextDim, 0, strings.Fields(lead)...)
		value, fg, attr := g.value, p.Text, vt.Attr(bold)
		if value == "" {
			value, fg, attr = g.hint, p.Muted, italic
			if g.must {
				fg = p.Amber
			}
		}
		if i != s.at {
			if width(value) <= c.w()/2 {
				word(fg, attr|underline, value)
			} else {
				word(fg, attr|underline, strings.Fields(value)...)
			}
			continue
		}
		w := width(value)
		if s.typing {
			w = max(width(s.entry.value())+1, 12)
		}
		w = min(w, c.w()-2)
		if x+w+3 > c.w() {
			x, y = -1, y+2
		}
		fx, fy = x+2, y
		c.wash(x+1, y, w+2, 1, p.FocusBg)
		if s.typing {
			s.entry.draw(c, x+2, y, w, "", p)
		} else {
			c.put(x+2, y, w, value, fg, attr)
			c.cell(x+1, y, '▌', p.Focus, 0)
		}
		x += w + 3
	}
	word(p.TextDim, 0, ".")
	return fx, fy
}

func (s *sentence) drawChoices(c canvas, x, y int, p render.Palette) {
	g := s.gaps[s.at]
	if g.choices == nil {
		note := "A few words an agent can act on, such as: move the retries into the queue"
		if g.money {
			note = "An amount, such as 1.50"
		}
		for i, l := range wrap(note, min(c.w()-x, 44)) {
			c.text(x, y+i, l, p.Muted)
		}
		return
	}
	list := s.options()
	s.hit.clamp(len(list))
	h := min(max(len(list), 1), 8, c.h()-y)
	w := min(54, c.w())
	box := c.sub(min(max(x-2, 0), c.w()-w), y, w, h)
	box.fill(p.SurfaceHi)
	if len(list) == 0 {
		box.put(2, 0, w-3, "Nothing has that name; esc leaves the gap as it was", p.TextDim, 0)
		return
	}
	from, to := s.hit.window(len(list), h)
	for i, o := range list[from:to] {
		row := box.sub(0, i, w, 1)
		if from+i == s.hit.at() {
			lit(row, p)
		}
		end := row.right(w-1, 0, tx(o.item.group, p.Muted))
		row.spans(2, 0, end-4, marked(o.item.label, o.hits, p.Text, p.Amber)...)
	}
}

type planRow struct {
	mark string
	text string
	tone func(render.Palette) vt.Color
}

// plan turns the sentence into what will happen, in order.
func (s *sentence) plan() []planRow {
	v := func(i int) string { return s.gaps[i].value }
	calm := func(p render.Palette) vt.Color { return p.TextDim }
	warm := func(p render.Palette) vt.Color { return p.Amber }
	var out []planRow
	if v(3) != "now" && v(3) != "" {
		out = append(out, planRow{"○", "Waits: " + v(3), warm})
	}
	who := v(0)
	if who == "" {
		who = "An agent"
	}
	out = append(out, planRow{"◐", who + " opens a pane in its own worktree", calm})
	if v(2) != "" {
		out = append(out, planRow{"●", "A lane appears under “" + v(2) + "”", calm})
		for _, t := range s.web {
			if t.title == v(2) && t.state == "blocked" {
				out = append(out, planRow{"✗", "That task is blocked, so this may wait too", warm})
			}
		}
	} else {
		out = append(out, planRow{"○", "It belongs to nothing yet", warm})
	}
	n, _ := strconv.ParseFloat(strings.TrimPrefix(v(4), "$"), 64)
	if n > 0 {
		out = append(out, planRow{"●", fmt.Sprintf("Stops at %s; %d%% of today's limit", v(4), int(n*10)), calm})
	}
	if v(5) != "" && v(5) != "nobody" {
		out = append(out, planRow{"?", "Tells " + strings.Replace(v(5), "me", "you", 1) + " when it " + v(6), calm})
	} else {
		out = append(out, planRow{"○", "Nobody is told; look for it in Finished", warm})
	}
	return out
}

func (s *sentence) drawPlan(c canvas, p render.Palette) {
	c.fill(p.Surface)
	x, y, step := 3, 3, 2
	if c.h() < 12 {
		x, y, step = 4, 1, 1
	}
	c.text(x, y, "What will happen", p.Muted)
	for _, r := range s.plan() {
		y += step
		lines := wrap(r.text, c.w()-x-4)
		c.text(x, y, r.mark, r.tone(p))
		for i, l := range lines {
			if step == 1 && i > 0 {
				break
			}
			c.text(x+2, y+i, l, r.tone(p))
			if i > 0 {
				y++
			}
		}
	}
}

func (s *sentence) drawSent(c canvas, p render.Palette) {
	h := 7
	c.wash(0, 0, c.w(), h, p.Surface)
	c.wash(0, 0, 1, h, p.Emerald)
	c.text(3, 2, "asked "+s.gaps[0].value, p.Emerald)
	c.put(3, 3, c.w()-5, s.gaps[1].value, p.Text, bold)
	c.text(3, 4, "You can take it back until the first change is made.", p.TextDim)
	rows := s.plan()
	for i, r := range rows {
		y := h + 1 + i*2
		if c.h() < 24 {
			y = h + 1 + i
		}
		// Steps light up in order as they really begin.
		switch at := i*12 + 6; {
		case s.sent > at+12:
			c.spans(3, y, c.w()-5, tx("● ", p.Emerald), tx(r.text, p.TextDim))
		case s.sent > at-6:
			c.spans(3, y, c.w()-5, tx(spinner(s.frame)+" ", p.Cyan), tx(r.text, p.Text))
		default:
			c.spans(3, y, c.w()-5, tx("○ "+r.text, p.Muted))
		}
	}
}
