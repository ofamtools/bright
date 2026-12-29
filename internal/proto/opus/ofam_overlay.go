package opus

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// anything is the dot menu in full: every change to one record in one flat,
// fuzzy list, with the record as it would become beside it.
type anything struct {
	web    map[string]thing
	order  []string
	card   cursor
	open   bool
	query  input
	at     cursor
	marked []string
	past   []map[string]thing
	clock  clock
	notice toast
}

func newAnything() proto.Component {
	return newComponent(proto.KindOverlay, "Anything, to this one",
		"Press . on a card for one list of everything it can do. Try “done”, “codex” or “fri”; tab collects several changes, and the card on the right shows the result.",
		&anything{web: workWeb(), order: []string{"scheduler", "waiting", "worktrees", "guide", "labels"}, open: true, query: newInput("")})
}

func (a *anything) id() string { return a.order[a.card.at()] }

// options lists each value as its own entry, so nothing needs a second menu.
func (a *anything) options() []menuItem {
	t := a.web[a.id()]
	var out []menuItem
	add := func(group, id, label, key string) {
		out = append(out, menuItem{id: id, group: group, label: label, key: key})
	}
	for _, s := range workStates {
		if s != t.state {
			add("state", "state:"+s, map[string]string{"todo": "Put it back to todo", "doing": "Start doing it", "blocked": "Mark it blocked", "review": "Ask for a review", "done": "Call it done"}[s], s[:1])
		}
	}
	for _, who := range []string{"claude", "codex", "gemini", "omp"} {
		add("give to", "who:"+who, "Give it to "+who, "")
	}
	for _, when := range []string{"today", "tomorrow", "Friday", "next week", "someday"} {
		if when != t.when {
			add("when", "when:"+when, "Move it to "+when, "")
		}
	}
	for _, it := range byTitle(a.web, "project", "task") {
		if it.id != a.id() && it.id != t.parent {
			add("part of", "parent:"+it.id, "Put it under "+it.label, "")
		}
	}
	for _, v := range []string{"high", "normal", "low"} {
		if !slices.Contains(t.extra, [2]string{"priority", v}) {
			add("priority", "priority:"+v, "Make it "+v+" priority", "")
		}
	}
	for _, l := range t.links {
		add("go to", "go:"+l, a.web[l].title, "")
	}
	return out
}

func (a *anything) found() []menuHit {
	var out []menuHit
	for _, it := range a.options() {
		if hits, score, ok := fuzzy(a.query.value(), it.label); ok {
			out = append(out, menuHit{it, hits, score})
		}
	}
	if !a.query.empty() {
		// Changes come before places to go, whatever the letters say.
		slices.SortStableFunc(out, func(x, y menuHit) int {
			if gx, gy := x.item.group == "go to", y.item.group == "go to"; gx != gy {
				if gx {
					return 1
				}
				return -1
			}
			return y.score - x.score
		})
	}
	return out
}

func (a *anything) hints() []proto.Hint {
	if !a.open {
		out := keys("j/k", "card to card")
		if len(a.past) > 0 {
			out = append(out, keys("u", "undo")...)
		}
		return append(out, keys(".", "anything to this one")...)
	}
	enter := "do it"
	if n := len(a.pending()); n > 1 {
		enter = fmt.Sprintf("do all %d", n)
	} else if len(a.marked) == 1 {
		enter = "do the marked one"
	}
	out := keys("type", "find", "up/down", "move", "tab", "collect", "enter", enter)
	if !a.query.empty() {
		return append(out, keys("esc", "clear")...)
	}
	return append(out, keys("esc", "close")...)
}

func (a *anything) handle(k keymap.Key) bool {
	if !a.open {
		if a.card.move(k, len(a.order)) {
			return true
		}
		switch k.Name {
		case ".", "enter":
			a.open, a.marked = true, nil
			a.query.set("")
			a.at.set(0)
		case "u":
			if n := len(a.past); n > 0 {
				a.web, a.past = a.past[n-1], a.past[:n-1]
				a.notice.show("Undone", 40)
			}
		default:
			return false
		}
		return true
	}
	list := a.found()
	a.at.clamp(len(list))
	switch {
	case k.Name == "esc":
		if a.query.empty() {
			a.open = false
		}
		a.query.set("")
	case k.Name == "tab":
		if len(list) > 0 {
			a.collect(list[a.at.at()].item.id)
			a.query.set("")
			a.at.set(0)
		}
	case k.Name == "enter":
		a.apply(a.pending())
	case a.at.arrows(k, len(list)):
	default:
		used := a.query.handle(k)
		a.at.set(0)
		return used
	}
	return true
}

func (a *anything) collect(id string) {
	if i := slices.Index(a.marked, id); i >= 0 {
		a.marked = slices.Delete(slices.Clone(a.marked), i, i+1)
		return
	}
	a.marked = with(a.marked, id)
}

// with adds a change and drops an earlier one to the same property.
func with(changes []string, id string) []string {
	prop, _, _ := strings.Cut(id, ":")
	return append(slices.DeleteFunc(slices.Clone(changes), func(m string) bool { return strings.HasPrefix(m, prop+":") }), id)
}

// pending is what enter would do now: the collected changes, and the lit one
// when it is the only one or was just looked for.
func (a *anything) pending() []string {
	list := a.found()
	if len(list) == 0 || len(a.marked) > 0 && a.query.empty() {
		return a.marked
	}
	a.at.clamp(len(list))
	return with(a.marked, list[a.at.at()].item.id)
}

func (a *anything) become(t thing, changes []string) thing {
	t.extra = slices.Clone(t.extra)
	for _, ch := range changes {
		prop, v, _ := strings.Cut(ch, ":")
		switch prop {
		case "state":
			t.state = v
		case "when":
			t.when = v
		case "parent":
			t.parent = v
		case "who":
			t.extra = append(slices.DeleteFunc(t.extra, func(e [2]string) bool { return e[0] == "given to" }), [2]string{"given to", v})
		case "priority":
			for i := range t.extra {
				if t.extra[i][0] == "priority" {
					t.extra[i][1] = v
				}
			}
		}
	}
	return t
}

func (a *anything) apply(todo []string) {
	if len(todo) == 0 {
		return
	}
	a.open = false
	if i := slices.IndexFunc(todo, func(s string) bool { return strings.HasPrefix(s, "go:") }); i >= 0 {
		to := strings.TrimPrefix(todo[i], "go:")
		if rest := slices.Delete(slices.Clone(todo), i, i+1); len(rest) > 0 {
			a.apply(rest)
		}
		if j := slices.Index(a.order, to); j >= 0 {
			a.card.set(j)
		}
		a.notice.show("Went to "+a.web[to].title, 50)
		return
	}
	next := map[string]thing{}
	for id, t := range a.web {
		next[id] = t
	}
	next[a.id()] = a.become(a.web[a.id()], todo)
	a.past = append(slices.Clone(a.past), a.web)
	a.web = next
	note := "1 change"
	if n := len(todo); n > 1 {
		note = fmt.Sprintf("%d changes", n)
	}
	a.notice.show(note+" to “"+a.web[a.id()].title+"”", 50)
}

func (a *anything) tick(now time.Time) bool {
	return a.notice.step(a.clock.steps(now, 80*time.Millisecond))
}

func (a *anything) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 12, p) {
		return
	}
	body := c.sub(2, 1, c.w()-4, c.h()-3)
	step := 4
	if body.h() < len(a.order)*4 {
		step = 3
	}
	for i, id := range a.order {
		t := a.web[id]
		card := body.sub(0, i*step, body.w(), 2)
		if card.h() < 2 {
			break
		}
		if i == a.card.at() {
			if a.open {
				card.fill(p.SurfaceHi)
			} else {
				lit(card, p)
			}
		}
		card.text(1, 0, workMark(t.state), workTone(t.state, p))
		x := card.right(card.w()-1, 0, tx(t.when, p.Muted))
		card.put(3, 0, x-5, t.title, p.Text, bold)
		say := t.state
		for _, e := range t.extra {
			if e[0] == "given to" {
				say += ", with " + e[1]
			}
		}
		if t.parent != "" {
			say += ", in " + a.web[t.parent].title
		}
		card.put(3, 1, card.w()-4, say, p.TextDim, 0)
	}
	foot(c, a.hints(), p)
	if n := a.notice.text(); n != "" {
		c.put(2, c.h()-2, c.w()-4, n, p.Emerald, 0)
	}
	if a.open {
		c.sub(0, 0, c.w(), c.h()-1).dim(p.Bg, 45)
		y := min(1+a.card.at()*step+2, max(c.h()-18, 1))
		if c.h() < 28 {
			y = 1
		}
		a.drawMenu(c.sub(2, y, c.w()-4, min(18, c.h()-y-1)), p)
	}
}

func (a *anything) drawMenu(c canvas, p render.Palette) {
	c.fill(p.Surface)
	w := c.w()
	if c.w() >= 74 {
		w = c.w() * 56 / 100
		side := c.sub(w, 0, c.w()-w, c.h())
		side.fill(p.SurfaceHi)
		a.drawAfter(side.inset(3, 1), p)
	}
	in := c.sub(3, 1, w-6, c.h()-2)
	a.query.draw(in, 0, 0, in.w(), "What should happen to it?", p)
	list := a.found()
	a.at.clamp(len(list))
	body := in.sub(0, 2, in.w(), in.h()-2)
	if len(list) == 0 {
		body.text(0, 0, "Nothing like that for this record.", p.TextDim)
		body.text(0, 1, "Esc shows everything again.", p.Muted)
		return
	}
	from, to := a.at.window(len(list), body.h())
	last := ""
	for i, hit := range list[from:to] {
		if from+i == a.at.at() {
			lit(c.sub(0, 3+i, w, 1), p)
		}
		if hit.item.group != last {
			body.text(0, i, hit.item.group, p.Muted)
			last = hit.item.group
		}
		if slices.Contains(a.marked, hit.item.id) {
			body.text(9, i, "◆", p.Amber)
		}
		body.spans(11, i, body.w()-11, marked(hit.item.label, hit.hits, p.Text, p.Amber)...)
	}
}

// drawAfter shows the record as it will be, with each changed line lit.
func (a *anything) drawAfter(c canvas, p render.Palette) {
	changes := a.pending()
	if len(changes) == 1 {
		if verb, to, _ := strings.Cut(changes[0], ":"); verb == "go" {
			t := a.web[to]
			c.text(0, 0, "You will see", p.Muted)
			c.spans(0, 2, c.w(), tx(workMark(t.state)+" ", workTone(t.state, p)), bo(t.title, p.Text))
			c.text(2, 3, t.kind+", "+t.state, thingColor(t.kind, p))
			for i, l := range wrap(t.say, c.w()-2) {
				c.text(2, 5+i, l, p.TextDim)
			}
			return
		}
	}
	was := a.web[a.id()]
	now := a.become(was, changes)
	c.text(0, 0, "It becomes", p.Muted)
	for i, l := range wrap(now.title, c.w()) {
		if i < 2 {
			c.bold(0, 2+i, l, p.Text)
		}
	}
	find := func(t thing, name string) string {
		for _, e := range t.extra {
			if e[0] == name {
				return e[1]
			}
		}
		return "nobody"
	}
	parent := func(t thing) string {
		if t.parent == "" {
			return "nothing"
		}
		return a.web[t.parent].title
	}
	rows := [][3]string{
		{"state", was.state, now.state},
		{"given to", find(was, "given to"), find(now, "given to")},
		{"when", was.when, now.when},
		{"priority", find(was, "priority"), find(now, "priority")},
		{"part of", parent(was), parent(now)},
	}
	for i, r := range rows {
		y := 5 + i
		c.text(0, y, r[0], p.Muted)
		if r[1] == r[2] {
			c.put(10, y, c.w()-10, r[2], p.TextDim, 0)
			continue
		}
		x := c.put(10, y, c.w()-10, r[2], p.Emerald, bold)
		c.put(x+2, y, c.w()-x-2, "was "+r[1], p.Muted, 0)
	}
	if n := len(a.marked); n > 0 {
		c.text(0, 11, fmt.Sprintf("◆ %d collected; tab adds more", n), p.Amber)
	}
}
