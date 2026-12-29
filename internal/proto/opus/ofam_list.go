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

const (
	asCards = iota
	asLines
	asDots
)

type workBand struct {
	name string
	ids  []string
}

// flow is everything open, in bands by who has to move next.
type flow struct {
	web    map[string]thing
	pinned map[string]bool
	at     cursor
	look   int
	menu   fuzzyMenu
	asks   string
	find   input
	typing bool
	clock  clock
	notice toast
}

func newFlow() proto.Component {
	return newComponent(proto.KindList, "What moves next",
		"Tasks grouped by who has to act: you, an agent, or nobody. Press v to go from cards to lines to dots; every dot still does everything.",
		&flow{web: workWeb(), pinned: map[string]bool{}, menu: newFuzzyMenu(), find: newInput("")})
}

func (f *flow) bands() []workBand {
	kinds := []string{"task"}
	if f.look == asDots {
		kinds = []string{"task", "lane", "agent", "question", "pr", "pipeline", "doc"}
	}
	out := []workBand{{name: "Needs you"}, {name: "Moving by itself"}, {name: "Waiting its turn"}, {name: "Finished"}}
	for _, it := range byTitle(f.web, kinds...) {
		t := f.web[it.id]
		if !contains(f.find.value(), t.title, t.say, t.state, t.kind) {
			continue
		}
		i := 2
		switch t.state {
		case "asking", "blocked", "failing":
			i = 0
		case "doing", "review":
			i = 1
		case "done":
			i = 3
		}
		out[i].ids = append(out[i].ids, it.id)
	}
	for i := range out {
		slices.SortStableFunc(out[i].ids, func(a, b string) int {
			return map[bool]int{true: 0, false: 1}[f.pinned[a]] - map[bool]int{true: 0, false: 1}[f.pinned[b]]
		})
	}
	return slices.DeleteFunc(out, func(b workBand) bool { return len(b.ids) == 0 })
}

func (f *flow) ids() []string {
	var out []string
	for _, b := range f.bands() {
		out = append(out, b.ids...)
	}
	return out
}

func (f *flow) target() string {
	ids := f.ids()
	if len(ids) == 0 {
		return ""
	}
	f.at.clamp(len(ids))
	return ids[f.at.at()]
}

func (f *flow) hints() []proto.Hint {
	if f.menu.isOpen() {
		return f.menu.hints()
	}
	if f.typing {
		return keys("type", "narrow", "enter", "keep", "esc", "clear")
	}
	move := "j/k"
	if f.look == asDots {
		move = "h/j/k/l"
	}
	out := keys(move, "move", "s", "state", "f", "pin", "v", []string{"as lines", "as dots", "as cards"}[f.look], "/", "find")
	if f.find.value() != "" {
		out = append(out, keys("esc", "clear")...)
	}
	return append(out, keys(".", "anything else")...)
}

func (f *flow) handle(k keymap.Key) bool {
	if f.menu.isOpen() {
		if id := f.menu.handle(k); id != "" {
			f.act(id)
		}
		return true
	}
	ids := f.ids()
	if f.typing {
		switch {
		case k.Name == "esc":
			f.find.set("")
			f.typing = false
		case k.Name == "enter":
			f.typing = false
		case f.at.arrows(k, len(ids)):
		default:
			f.at.set(0)
			return f.find.handle(k)
		}
		return true
	}
	if f.look == asDots && slices.Contains([]string{"j", "k", "down", "up"}, k.Name) {
		f.jumpBand(map[bool]int{true: 1, false: -1}[k.Name == "j" || k.Name == "down"])
		return true
	}
	if f.look == asDots && slices.Contains([]string{"h", "l", "left", "right"}, k.Name) {
		k.Name = map[bool]string{true: "down", false: "up"}[k.Name == "l" || k.Name == "right"]
	}
	if f.at.move(k, len(ids)) {
		return true
	}
	id := f.target()
	switch k.Name {
	case "v":
		f.look = (f.look + 1) % 3
		f.follow(id)
	case "/":
		f.typing = true
	case "s", ".", "f", "enter":
		if id == "" {
			return true
		}
		switch k.Name {
		case "s":
			f.act("state")
		case "f":
			if f.pinned[id] {
				delete(f.pinned, id)
			} else {
				f.pinned[id] = true
			}
			f.follow(id)
		default:
			f.asks = ""
			f.menu.show(f.web[id].title, actionsFor(f.web, id))
		}
	case "esc":
		if f.find.value() == "" {
			return false
		}
		f.find.set("")
		f.follow(id)
	default:
		return false
	}
	return true
}

// follow keeps focus on a record when the list around it changes.
func (f *flow) follow(id string) {
	if i := slices.Index(f.ids(), id); i >= 0 {
		f.at.set(i)
		return
	}
	if parent := f.web[id].parent; parent != "" {
		if i := slices.Index(f.ids(), parent); i >= 0 {
			f.at.set(i)
			return
		}
	}
	f.at.clamp(len(f.ids()))
}

func (f *flow) jumpBand(dir int) {
	start, at, col := 0, 0, 0
	bands := f.bands()
	starts := []int{}
	for i, b := range bands {
		starts = append(starts, start)
		if f.at.at() >= start && f.at.at() < start+len(b.ids) {
			at, col = i, f.at.at()-start
		}
		start += len(b.ids)
	}
	if to := at + dir; to >= 0 && to < len(bands) {
		f.at.set(starts[to] + min(col, len(bands[to].ids)-1))
	}
}

func (f *flow) act(id string) {
	target := f.target()
	t := f.web[target]
	verb, arg, _ := strings.Cut(id, ":")
	set := func(state string) {
		t.say = "You moved it from " + t.state + " to " + state + "."
		t.state, t.when = state, "now"
		f.web[target] = t
		f.asks = ""
		f.notice.show(t.title+", now "+state, 50)
		f.follow(target)
	}
	switch {
	case f.asks == "state" && slices.Contains(workStates, id):
		set(id)
	case f.asks == "parent":
		t.parent = id
		f.web[target] = t
		f.asks = ""
		f.notice.show("Moved under "+f.web[id].title, 50)
	case verb == "state":
		f.asks = "state"
		f.menu.show(t.title, stateItems())
	case verb == "parent":
		f.asks = "parent"
		f.menu.show("Move “"+t.title+"” under", byTitle(f.web, "project"))
	case verb == "set":
		set(arg)
	case verb == "say":
		f.notice.show(arg, 50)
	case verb == "go":
		f.find.set("")
		if !slices.Contains(f.ids(), arg) {
			f.look = asDots
		}
		f.follow(arg)
	case verb == "props":
		var items []menuItem
		for _, r := range properties(f.web, target) {
			items = append(items, menuItem{id: "say:" + r[0] + " is " + r[1], group: r[0], label: r[1]})
		}
		f.asks = ""
		f.menu.show("Every property", items)
	}
}

func (f *flow) tick(now time.Time) bool {
	return f.notice.step(f.clock.steps(now, 80*time.Millisecond))
}

func (f *flow) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 12, p) {
		return
	}
	asking, moving := 0, 0
	for _, t := range f.web {
		if t.kind == "question" && t.state == "asking" {
			asking++
		}
		if t.kind == "agent" && t.state == "doing" {
			moving++
		}
	}
	say := []span{tx("? ", p.Amber), bo(fmt.Sprintf("%d wait for you", asking), p.Text), tx(fmt.Sprintf("    ◐ %d moving", moving), p.Cyan)}
	c.wash(0, 0, c.w(), 3, p.Surface)
	c.spans(3, 1, c.w()-5, say...)
	body := c.sub(2, 4, c.w()-4, c.h()-6)
	if f.typing || f.find.value() != "" {
		c.wash(0, 1, c.w(), 1, p.Surface)
		c.text(3, 1, "/", p.Cyan)
		if f.typing {
			f.find.draw(c, 5, 1, c.w()-8, "a title, a state, a word", p)
		} else {
			c.text(5, 1, f.find.value(), p.TextDim)
		}
	}
	id := f.target()
	switch {
	case id == "":
		body.text(1, 1, "Nothing matches “"+f.find.value()+"”.", p.Text)
		body.text(1, 2, "Esc brings everything back.", p.TextDim)
	case f.look == asDots:
		f.drawDots(body, id, p)
	default:
		f.drawBands(body, id, p)
	}
	foot(c, f.hints(), p)
	if n := f.notice.text(); n != "" {
		c.put(2, c.h()-2, c.w()-4, n, p.Emerald, 0)
	}
	if f.menu.isOpen() {
		f.menu.draw(c, c.w()-58, 4, 56, p)
	}
}

func (f *flow) drawBands(c canvas, focus string, p render.Palette) {
	type piece struct {
		head string
		id   string
		y    int
	}
	size := 4
	if f.look == asLines {
		size = 1
	} else if c.h() < 24 {
		size = 3
	}
	var parts []piece
	y, end := 0, 0
	for i, b := range f.bands() {
		if i > 0 && size != 4 {
			y++
		}
		parts = append(parts, piece{b.name, "", y})
		y++
		for _, id := range b.ids {
			parts = append(parts, piece{"", id, y})
			y += size
			if id == focus {
				end = y
			}
		}
	}
	off := 0
	if end > c.h() {
		off = end - c.h()
	}
	for _, part := range parts {
		at := part.y - off
		if part.id == "" {
			if at >= 0 && at < c.h() {
				fg := p.TextDim
				if part.head == "Needs you" {
					fg = p.Amber
				}
				c.text(1, at, part.head, fg)
			}
			continue
		}
		h := min(size, 3)
		if at < 0 || at+min(h, 2) > c.h() {
			continue
		}
		f.drawCard(c.sub(0, at, c.w(), h), part.id, part.id == focus, p)
	}
}

func (f *flow) drawCard(c canvas, id string, here bool, p render.Palette) {
	t := f.web[id]
	if here {
		lit(c.sub(0, 0, c.w(), min(c.h(), 2)), p)
	}
	mark := workMark(t.state)
	c.text(1, 0, mark, workTone(t.state, p))
	// The dots hold one place each on every card, so they scan as columns.
	x := c.w() - 30
	if c.w() < 64 {
		x = c.w() - 12
	}
	title := []span{bo(t.title, p.Text)}
	if f.pinned[id] {
		title = append(title, tx("  ◆", p.Amber))
	}
	c.spans(3, 0, x-5, title...)
	dots(c, x, 0, f.web, t.links, "lane", p)
	if c.w() >= 64 {
		dots(c, x+8, 0, f.web, t.links, "agent", p)
		for _, l := range t.links {
			if pr := f.web[l]; pr.kind == "pr" {
				c.text(x+12, 0, "#"+pr.extra[0][1], workTone(pr.state, p))
			}
		}
		c.right(c.w()-1, 0, tx(t.when, p.Muted))
	}
	if c.h() > 1 {
		c.put(3, 1, c.w()-4, t.say, p.TextDim, 0)
	}
}

// drawDots is the whole web at two cells a record, with the focused one in words.
func (f *flow) drawDots(c canvas, focus string, p render.Palette) {
	y := 0
	for _, b := range f.bands() {
		c.text(1, y, b.name, p.TextDim)
		x := 20
		for _, id := range b.ids {
			t := f.web[id]
			if x+3 > c.w() {
				x = 20
				y++
			}
			if id == focus {
				c.wash(x-1, y, 3, 1, p.FocusBg)
				c.cell(x-1, y, '▌', p.Focus, 0)
			}
			c.text(x, y, workMark(t.state), workTone(t.state, p))
			x += 3
		}
		y += 2
	}
	t := f.web[focus]
	y++
	c.spans(1, y, c.w()-2, tx(t.kind, thingColor(t.kind, p)), tx("   "+t.when, p.Muted))
	c.put(1, y+1, c.w()-2, t.title, p.Text, bold)
	c.put(1, y+2, c.w()-2, t.say, p.TextDim, 0)
	for i, id := range t.links {
		l := f.web[id]
		c.spans(1, y+4+i, c.w()-2, tx(workMark(l.state)+" ", workTone(l.state, p)), tx(l.title, p.TextDim), tx("  "+l.kind, p.Muted))
	}
}
