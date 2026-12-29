package opus

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

type visit struct {
	id   string
	card int
}

// webPage is one page for every kind of record: the record, and everything it touches.
type webPage struct {
	web    map[string]thing
	id     string
	card   cursor
	trail  []visit
	menu   fuzzyMenu
	asks   string // what the open menu is choosing: "", state, parent
	props  bool
	prop   cursor
	entry  input
	typing bool
	frame  int
	clock  clock
	notice toast
}

func newWebPage() proto.Component {
	return newComponent(proto.KindPage, "A task and its web",
		"One task with its lanes, agents, pull request, question and documents. Enter any card and the page turns to it; . does anything to it.",
		&webPage{web: workWeb(), id: "waiting", menu: newFuzzyMenu(), entry: newInput("")})
}

var leftKinds = []string{"task", "lane", "agent"}

// sides splits the linked records: work on the left, what surrounds it on the right.
func (g *webPage) sides() (left, right []string) {
	t := g.web[g.id]
	links := t.links
	if t.parent != "" && !slices.Contains(links, t.parent) {
		links = append(slices.Clone(links), t.parent)
	}
	order := []string{"task", "lane", "agent", "question", "pr", "pipeline", "doc", "project"}
	for _, kind := range order {
		for _, id := range links {
			if g.web[id].kind != kind {
				continue
			}
			if slices.Contains(leftKinds, kind) {
				left = append(left, id)
			} else {
				right = append(right, id)
			}
		}
	}
	return left, right
}

func (g *webPage) cards() []string {
	left, right := g.sides()
	return append(left, right...)
}

// target is the record an action applies to: the focused card.
func (g *webPage) target() string {
	cards := g.cards()
	if len(cards) == 0 {
		return g.id
	}
	g.card.clamp(len(cards))
	return cards[g.card.at()]
}

func (g *webPage) hints() []proto.Hint {
	switch {
	case g.menu.isOpen():
		return g.menu.hints()
	case g.typing:
		return keys("type", "edit", "enter", "keep", "esc", "cancel")
	case g.props:
		return keys("j/k", "move", "enter", "edit", "esc", "close")
	}
	out := keys("j/k/h/l", "card to card", "enter", "turn to it", "s", "state", "p", "properties")
	if len(g.trail) > 0 {
		out = append(out, keys("esc", "back")...)
	}
	return append(out, keys(".", "anything else")...)
}

func (g *webPage) handle(k keymap.Key) bool {
	if g.menu.isOpen() {
		if id := g.menu.handle(k); id != "" {
			g.act(id)
		}
		return true
	}
	if g.props {
		return g.handleProps(k)
	}
	left, right := g.sides()
	at := g.card.at()
	switch k.Name {
	case "j", "down":
		if at != len(left)-1 && at < len(left)+len(right)-1 {
			g.card.set(at + 1)
		}
	case "k", "up":
		if at != len(left) && at > 0 {
			g.card.set(at - 1)
		}
	case "l", "right", "tab":
		if at < len(left) && len(right) > 0 {
			g.card.set(len(left) + min(at, len(right)-1))
		} else if k.Name == "tab" {
			g.card.set(0)
		}
	case "h", "left":
		if at >= len(left) && len(left) > 0 {
			g.card.set(min(at-len(left), len(left)-1))
		}
	case "enter":
		g.turn(g.target())
	case ".":
		g.asks = ""
		g.menu.show(g.web[g.target()].title, actionsFor(g.web, g.target()))
	case "s":
		g.act("state")
	case "p":
		g.act("props")
	case "esc":
		if len(g.trail) == 0 {
			return false
		}
		last := g.trail[len(g.trail)-1]
		g.trail = g.trail[:len(g.trail)-1]
		g.id = last.id
		g.card.set(last.card)
	default:
		return false
	}
	return true
}

// turn makes a card the subject of the page.
func (g *webPage) turn(id string) {
	if id == g.id {
		return
	}
	g.trail = append(slices.Clone(g.trail), visit{g.id, g.card.at()})
	g.id = id
	g.card.set(0)
}

func (g *webPage) act(id string) {
	target := g.target()
	t := g.web[target]
	verb, arg, _ := strings.Cut(id, ":")
	switch {
	case g.asks == "state" && slices.Contains(workStates, id):
		g.change(target, func(t *thing) { t.state = id }, t.title+", now "+id)
	case g.asks == "parent" && g.web[id].title != "":
		g.change(target, func(t *thing) { t.parent = id }, "Moved under "+g.web[id].title)
	case verb == "state":
		g.asks = "state"
		g.menu.show(t.title, stateItems())
	case verb == "parent":
		g.asks = "parent"
		items := slices.DeleteFunc(byTitle(g.web, "project", "task"), func(it menuItem) bool { return it.id == target })
		g.menu.show("Move “"+t.title+"” under", items)
	case verb == "props":
		g.props = true
		g.prop.set(0)
	case verb == "go":
		g.turn(arg)
	case verb == "set":
		g.change(target, func(t *thing) { t.state = arg }, t.title+", now "+arg)
	case verb == "say":
		g.notice.show(arg, 50)
	}
}

func (g *webPage) change(id string, edit func(*thing), note string) {
	t := g.web[id]
	edit(&t)
	t.when = "now"
	g.web[id] = t
	g.asks = ""
	g.notice.show(note, 50)
}

func (g *webPage) handleProps(k keymap.Key) bool {
	id := g.target()
	rows := properties(g.web, id)
	if g.typing {
		switch k.Name {
		case "esc":
			g.typing = false
		case "enter":
			g.typing = false
			g.write(id, rows[g.prop.at()][0], strings.TrimSpace(g.entry.value()))
		default:
			return g.entry.handle(k)
		}
		return true
	}
	if g.prop.move(k, len(rows)) {
		return true
	}
	switch k.Name {
	case "enter", "e":
		switch name := rows[g.prop.at()][0]; name {
		case "state":
			g.act("state")
		case "part of":
			g.act("parent")
		default:
			g.typing = true
			g.entry.set(rows[g.prop.at()][1])
		}
	case "esc", "p":
		g.props = false
	default:
		return false
	}
	return true
}

func (g *webPage) write(id, name, value string) {
	if value == "" {
		g.notice.show("Nothing changed: "+name+" was left empty", 50)
		return
	}
	if name == "id" {
		g.rename(id, value)
		return
	}
	g.change(id, func(t *thing) {
		switch name {
		case "title":
			t.title = value
		case "about":
			t.say = value
		case "kind":
			if thing := strings.ToLower(value); slices.Contains([]string{"project", "task", "lane", "agent", "pr", "question", "doc", "pipeline"}, thing) {
				t.kind = thing
			}
		case "last moved":
			t.when = value
		default:
			t.extra = slices.Clone(t.extra)
			for i := range t.extra {
				if t.extra[i][0] == name {
					t.extra[i][1] = value
				}
			}
		}
	}, "Changed "+name)
}

// rename changes an id and every link to it.
func (g *webPage) rename(id, to string) {
	if _, taken := g.web[to]; taken {
		g.notice.show("Another record already uses that id", 50)
		return
	}
	g.web[to] = g.web[id]
	delete(g.web, id)
	for key, t := range g.web {
		t.links = slices.Clone(t.links)
		for i := range t.links {
			if t.links[i] == id {
				t.links[i] = to
			}
		}
		if t.parent == id {
			t.parent = to
		}
		g.web[key] = t
	}
	for i := range g.trail {
		if g.trail[i].id == id {
			g.trail[i].id = to
		}
	}
	g.notice.show("Changed id, and every link to it", 50)
}

func (g *webPage) tick(now time.Time) bool {
	n := g.clock.steps(now, 80*time.Millisecond)
	return g.notice.step(n)
}

func (g *webPage) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 12, p) {
		return
	}
	t := g.web[g.id]
	top := g.drawHero(c, t, p)
	body := c.sub(2, top, c.w()-4, c.h()-top-2)
	left, right := g.sides()
	g.card.clamp(len(left) + len(right))
	switch {
	case len(left)+len(right) == 0:
		body.text(0, 0, "Nothing is connected to this yet.", p.TextDim)
	case c.w() < 72 || len(left) == 0 || len(right) == 0:
		g.drawColumn(body, append(slices.Clone(left), right...), 0, g.card.at(), p)
	default:
		lw := body.w()*58/100 - 2
		g.drawColumn(body.sub(0, 0, lw, body.h()), left, 0, g.card.at(), p)
		g.drawColumn(body.sub(lw+4, 0, body.w()-lw-4, body.h()), right, len(left), g.card.at(), p)
	}
	foot(c, g.hints(), p)
	if n := g.notice.text(); n != "" {
		c.wash(0, c.h()-2, c.w(), 1, p.Bg)
		c.put(2, c.h()-2, c.w()-4, n, p.Emerald, 0)
	}
	if g.props {
		g.drawProps(c, p)
	}
	if g.menu.isOpen() {
		// Open beside the focused card, over the other side.
		x := c.w() - 58
		if g.card.at() >= len(left) && len(left) > 0 {
			x = 2
		}
		g.menu.draw(c, x, top, 56, p)
	}
}

// drawHero is a full-width band: where this sits, what it is, how it stands.
func (g *webPage) drawHero(c canvas, t thing, p render.Palette) int {
	h := 7
	if c.h() < 28 {
		h = 5
	}
	pad := (h - 3) / 2
	c.wash(0, 0, c.w(), h, p.Surface)
	c.wash(0, 0, 1, h, thingColor(t.kind, p))
	trail := []span{tx(t.kind, thingColor(t.kind, p))}
	if t.parent != "" {
		trail = append(trail, tx("  in  ", p.Muted), tx(g.web[t.parent].title, p.TextDim))
	}
	c.spans(3, pad, c.w()-5, trail...)
	x := c.right(c.w()-2, pad+1, tx(workMark(t.state)+" "+t.state, workTone(t.state, p)))
	c.put(3, pad+1, x-5, t.title, p.Text, bold)
	c.put(3, pad+2, c.w()-5, t.say, p.TextDim, 0)
	return h + 1
}

var kindHeadings = map[string]string{"task": "Tasks", "lane": "Lanes", "agent": "Agents", "question": "Questions", "pr": "Pull requests", "pipeline": "Pipelines", "doc": "Documents", "project": "Part of"}

func (g *webPage) drawColumn(c canvas, ids []string, base, focus int, p render.Palette) {
	// Cards take two rows, headings one, and groups are a blank row apart.
	type row struct{ card, y int }
	var at []row
	y, kind := 0, ""
	heads := map[int]string{}
	for i, id := range ids {
		if k := g.web[id].kind; k != kind {
			if kind != "" {
				y++
			}
			heads[y] = k
			kind = k
			y++
		}
		at = append(at, row{i, y})
		y += 2
	}
	off := 0
	if f := focus - base; f >= 0 && f < len(at) {
		off = max(at[f].y+2-c.h(), 0)
	}
	for hy, k := range heads {
		if hy >= off && hy-off+3 <= c.h() {
			c.text(1, hy-off, kindHeadings[k], thingColor(k, p))
		}
	}
	for _, r := range at {
		if r.y < off || r.y-off+2 > c.h() {
			continue
		}
		t := g.web[ids[r.card]]
		card := c.sub(0, r.y-off, c.w(), 2)
		if base+r.card == focus {
			lit(card, p)
		}
		x := card.right(card.w()-1, 0, tx(t.when, p.Muted))
		card.text(1, 0, workMark(t.state), workTone(t.state, p))
		card.put(3, 0, x-5, t.title, p.Text, 0)
		card.put(3, 1, card.w()-4, t.say, p.TextDim, 0)
	}
}

// drawProps shows every property of the focused record, its id included.
func (g *webPage) drawProps(c canvas, p render.Palette) {
	id := g.target()
	rows := properties(g.web, id)
	w := min(c.w()-4, 56)
	d := c.sub(c.w()-w, 0, w, c.h()-1)
	d.fill(p.SurfaceHi)
	in := d.inset(2, 1)
	in.put(0, 0, in.w(), g.web[id].title, p.Text, bold)
	from, to := g.prop.window(len(rows), in.h()-2)
	for y, r := range rows[from:to] {
		row := in.sub(0, 2+y, in.w(), 1)
		here := from+y == g.prop.at()
		if here {
			d.wash(0, 3+y, d.w(), 1, p.FocusBg)
			d.cell(0, 3+y, '▌', p.Focus, 0)
		}
		row.put(0, 0, 11, r[0], p.TextDim, 0)
		if here && g.typing {
			g.entry.draw(row, 12, 0, row.w()-12, "", p)
		} else {
			row.put(12, 0, row.w()-12, r[1], p.Text, 0)
		}
	}
}
