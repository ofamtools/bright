package opus

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type stretch struct {
	from  int // minute it began; it lasts until the next one
	state string
}

type moment struct {
	at    int
	kind  string // lane, pr, question, failing, done, doc
	title string
	say   string
	open  bool // still waits for you
}

type stream struct {
	name    string
	does    string
	states  []stretch
	moments []moment
}

type arrival struct {
	stream int
	m      moment
	state  string
}

// river is the working day of every agent and pipeline on one canvas, live.
type river struct {
	streams []stream
	next    []arrival
	now     int // minutes since 11:30
	row     int
	pick    int
	scale   int // minutes to a cell
	held    bool
	fresh   int
	menu    fuzzyMenu
	clock   clock
	fast    clock
	notice  toast
}

func newRiver() proto.Component {
	return newComponent(proto.KindFeedback, "The day so far",
		"Every agent and pipeline as a stream, with a mark where something happened. Walk mark to mark, press n for what waits on you, a to answer.",
		&river{now: 184, scale: 2, row: 1, pick: 2, menu: newFuzzyMenu(), streams: []stream{
			{"claude", "Keep a waiting question", []stretch{{12, "doing"}, {78, "idle"}, {96, "doing"}}, []moment{
				{40, "lane", "The turn's end keeps the mark", "First lane finished, after 28 minutes.", false},
				{74, "pr", "Keep a waiting question, #222", "Opened with 31 lines added and 6 removed.", false},
				{131, "lane", "The inbox shows the question", "Second lane finished.", false},
				{164, "question", "Does an answer typed in the terminal count?", "claude picked yes and went on. You can still change it.", true}}},
			{"codex", "Rebase the scheduler branch", []stretch{{30, "doing"}, {124, "asking"}}, []moment{
				{66, "pr", "Schedule catch-up runs, #221", "Opened as a draft.", false},
				{103, "failing", "One test fails on the old base", "TestCatchUp expects the new queue.", false},
				{124, "question", "Which branch should the scheduler sit on?", "codex has stopped until you answer.", true}}},
			{"claude", "Clean up merged worktrees", []stretch{{88, "doing"}}, []moment{
				{112, "done", "Three worktrees removed", "2.1 GB came back.", false},
				{172, "question", "Keep the two uncommitted files?", "Notes about retries, never committed.", true}}},
			{"nightly triage", "ran at 12:20", []stretch{{50, "doing"}, {58, "idle"}}, []moment{
				{58, "done", "41 issues labelled", "It stopped at its $0.50 limit with 9 left.", false}}},
			{"pull request review", "runs on every push", []stretch{{75, "doing"}, {84, "idle"}, {133, "doing"}, {141, "idle"}, {180, "doing"}}, []moment{
				{84, "doc", "Three comments on #222", "Two small ones and one about the hook order.", false},
				{141, "done", "#222 passed its second review", "Every comment was handled.", false}}},
		}, next: []arrival{
			{4, moment{0, "done", "#222 passed its third review", "Nothing left to change.", false}, "idle"},
			{0, moment{0, "lane", "An answer clears the mark", "Third lane finished; the task can close.", false}, "idle"},
			{2, moment{0, "doc", "Wrote down what it removed", "A short note under the task.", false}, "doing"},
			{3, moment{0, "done", "The last 9 issues labelled", "It ran again within its limit.", false}, "idle"},
		}})
}

func (r *river) focus() *moment { return &r.streams[r.row].moments[r.pick] }

func (r *river) waiting() [][2]int {
	var out [][2]int
	for i, s := range r.streams {
		for j, m := range s.moments {
			if m.open {
				out = append(out, [2]int{i, j})
			}
		}
	}
	return out
}

func (r *river) hints() []proto.Hint {
	if r.menu.isOpen() {
		return r.menu.hints()
	}
	out := keys("h/l", "mark to mark", "j/k", "stream")
	if len(r.waiting()) > 0 {
		out = append(out, keys("n", "next for you")...)
	}
	if r.focus().open {
		out = append(out, keys("a", "answer")...)
	}
	out = append(out, keys("+/-", "closer or wider")...)
	if r.held {
		out = append(out, keys("space", "let it flow")...)
	} else {
		out = append(out, keys("space", "hold")...)
	}
	return append(out, keys(".", "anything else")...)
}

func (r *river) handle(k keymap.Key) bool {
	if r.menu.isOpen() {
		if id := r.menu.handle(k); id != "" {
			r.act(id)
		}
		return true
	}
	switch k.Name {
	case "l", "right":
		r.pick = min(r.pick+1, len(r.streams[r.row].moments)-1)
	case "h", "left":
		r.pick = max(r.pick-1, 0)
	case "j", "down":
		r.stream(r.row + 1)
	case "k", "up":
		r.stream(r.row - 1)
	case "n":
		list := r.waiting()
		if len(list) == 0 {
			return true
		}
		i := slices.IndexFunc(list, func(w [2]int) bool { return w[0] > r.row || w[0] == r.row && w[1] > r.pick })
		r.row, r.pick = list[max(i, 0)][0], list[max(i, 0)][1]
	case "a", "enter":
		if r.focus().open {
			r.menu.show(r.focus().title, r.answers())
		}
	case ".":
		items := r.answers()
		items = append(items,
			menuItem{id: "say:Attached to the pane", group: "go to", label: "Its pane, at that moment"},
			menuItem{id: "say:Opened the transcript there", group: "go to", label: "The transcript"},
			menuItem{id: "say:Copied a link to this moment", group: "do", label: "Copy a link to this moment"},
			menuItem{id: "say:It is in tomorrow's report", group: "do", label: "Put it in the daily report"})
		r.menu.show(r.focus().title, items)
	case "+", "=":
		r.scale = max(r.scale-1, 1)
	case "-", "_":
		r.scale = min(r.scale+1, 4)
	case "space":
		r.held = !r.held
	case "esc":
		if !r.held {
			return false
		}
		r.held = false
	default:
		return false
	}
	return true
}

func (r *river) answers() []menuItem {
	if !r.focus().open {
		return nil
	}
	first := map[int][]string{0: {"Yes, it counts", "No, only the inbox counts"}, 1: {"main", "The catch-up branch"}, 2: {"Keep them", "Throw them away"}}[r.row]
	var out []menuItem
	for _, l := range append(first, "Let the agent decide") {
		out = append(out, menuItem{id: "answer:" + l, group: "answer", label: l})
	}
	return out
}

// stream moves to another row and to its mark nearest in time.
func (r *river) stream(to int) {
	if to < 0 || to >= len(r.streams) {
		return
	}
	at := r.focus().at
	r.row, r.pick = to, 0
	for i, m := range r.streams[to].moments {
		if max(m.at-at, at-m.at) < max(r.focus().at-at, at-r.focus().at) {
			r.pick = i
		}
	}
}

func (r *river) act(id string) {
	verb, arg, _ := strings.Cut(id, ":")
	if verb == "say" {
		r.notice.show(arg, 50)
		return
	}
	m := r.focus()
	m.open = false
	m.say = "You answered: " + arg + "."
	s := &r.streams[r.row]
	if s.states[len(s.states)-1].state == "asking" {
		s.states = append(slices.Clone(s.states), stretch{r.now, "doing"})
	}
	r.notice.show(s.name+" has your answer and goes on", 50)
}

func (r *river) tick(now time.Time) bool {
	changed := r.notice.step(r.fast.steps(now, 80*time.Millisecond))
	n := r.clock.steps(now, 900*time.Millisecond)
	if n == 0 || r.held {
		return changed
	}
	for range min(n, 30) {
		r.now++
		if r.fresh++; r.fresh%8 == 0 && len(r.next) > 0 {
			a := r.next[0]
			r.next = r.next[1:]
			a.m.at = r.now
			s := &r.streams[a.stream]
			s.moments = append(slices.Clone(s.moments), a.m)
			s.states = append(slices.Clone(s.states), stretch{r.now, a.state})
		}
	}
	return true
}

func momentMark(m moment, p render.Palette) (string, vt.Color) {
	switch m.kind {
	case "question":
		if m.open {
			return "?", p.Amber
		}
		return "●", p.Emerald
	case "failing":
		return "✗", p.Rose
	case "pr":
		return "◆", p.Pink
	case "lane":
		return "●", p.Violet
	case "doc":
		return "■", p.Cyan
	}
	return "●", p.Emerald
}

func dayTime(minute int) string {
	t := 11*60 + 30 + minute
	return fmt.Sprintf("%02d:%02d", t/60%24, t%60)
}

func (r *river) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 15, p) {
		return
	}
	r.drawNow(c, p)
	tall := c.h() >= 28
	top, step := 5, 2
	if tall {
		top, step = 7, 4
	}
	nameW := 30
	if c.w() < 90 {
		nameW = 21
	}
	area := c.sub(nameW, top, c.w()-nameW-3, len(r.streams)*step+1)
	// The window ends now, unless the focused mark is older than it can hold.
	end := r.now + 2*r.scale
	if at := r.focus().at; at < end-(area.w()-2)*r.scale {
		end = at + (area.w()-2)*r.scale
	}
	x := func(minute int) int { return area.w() - 1 - (end-minute)/r.scale }
	every := map[int]int{1: 15, 2: 30, 3: 60, 4: 60}[r.scale]
	for t := (end + 30) / every * every; t > -120; t -= every {
		if at := x(t - 30); at >= 0 && at+5 <= area.w() && t-30 < r.now-3*r.scale {
			area.text(at, 0, dayTime(t-30), p.Muted)
		}
	}
	if at := x(r.now); at >= 3 && at < area.w() {
		area.right(at+1, 0, bo("now", p.Text))
	}
	for i, s := range r.streams {
		y := 2 + i*step - (4-step)/2
		here := i == r.row
		fg := p.TextDim
		if here {
			fg = p.Text
		}
		c.put(3, top+y, nameW-5, s.name, fg, boldIf(here))
		if tall {
			c.put(3, top+y+1, nameW-5, s.does, p.Muted, 0)
		}
		r.drawStream(area, y, s, here, x, p)
	}
	used := top + len(r.streams)*step + 1
	r.drawMoment(c.sub(0, used, c.w(), c.h()-used-1), p)
	foot(c, r.hints(), p)
	if n := r.notice.text(); n != "" {
		c.put(3, c.h()-2, c.w()-6, n, p.Emerald, 0)
	}
	if r.menu.isOpen() {
		r.menu.draw(c, c.w()/2-26, top, 52, p)
	}
}

func (r *river) drawNow(c canvas, p render.Palette) {
	working, asking := 0, len(r.waiting())
	for _, s := range r.streams {
		if s.states[len(s.states)-1].state == "doing" {
			working++
		}
	}
	h, y := 3, 1
	if c.h() >= 28 {
		h, y = 5, 2
	}
	c.wash(0, 0, c.w(), h, p.Surface)
	need := []span{tx("? ", p.Amber), bo(fmt.Sprintf("%d wait for you", asking), p.Text)}
	if asking == 1 {
		need = []span{tx("? ", p.Amber), bo("1 waits for you", p.Text)}
	}
	if asking == 0 {
		need = []span{tx("● ", p.Emerald), bo("Nothing waits for you", p.Text)}
	}
	c.spans(3, y, c.w()-14, append(need, tx(fmt.Sprintf("    ◐ %d moving", working), p.Cyan))...)
	state := []span{tx(dayTime(r.now), p.TextDim)}
	if r.held {
		state = []span{bo("held at ", p.Amber), tx(dayTime(r.now), p.TextDim)}
	}
	c.right(c.w()-3, y, state...)
}

func (r *river) drawStream(c canvas, y int, s stream, here bool, x func(int) int, p render.Palette) {
	for i, st := range s.states {
		to := r.now
		if i+1 < len(s.states) {
			to = s.states[i+1].from
		}
		a, b := max(x(st.from), 0), min(x(to), c.w()-1)
		if b < 0 || a >= c.w() {
			continue
		}
		glyph, fg := '━', mix(p.Bg, p.Cyan, 55)
		switch st.state {
		case "asking":
			glyph, fg = '╌', p.Amber
		case "idle":
			glyph, fg = '·', p.Border
		}
		if here && st.state == "doing" {
			fg = p.Cyan
		}
		c.hline(a, y, b-a+1, glyph, fg)
	}
	for i, m := range s.moments {
		at := x(m.at)
		if at < 0 || at >= c.w() {
			continue
		}
		mark, fg := momentMark(m, p)
		if here && i == r.pick {
			c.wash(at-1, y, 3, 1, p.FocusBg)
			c.cell(at-1, y, '▐', p.Focus, 0)
			c.cell(at+1, y, '▌', p.Focus, 0)
		}
		c.text(at, y, mark, fg)
	}
}

// drawMoment puts the focused mark into words.
func (r *river) drawMoment(c canvas, p render.Palette) {
	m := r.focus()
	s := r.streams[r.row]
	mark, fg := momentMark(*m, p)
	y := 0
	if c.h() > 6 {
		y = 1
	}
	c.spans(3, y, c.w()-6, tx(mark+" ", fg), tx(dayTime(m.at), p.TextDim), tx("   "+s.name+", "+s.does, p.Muted))
	c.put(5, y+1, c.w()-8, m.title, p.Text, bold)
	c.put(5, y+2, c.w()-8, m.say, p.TextDim, 0)
}
