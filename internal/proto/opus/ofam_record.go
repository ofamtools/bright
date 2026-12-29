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

type wayOut struct {
	name   string
	points []string // one per aspect, in the same order for every way
	effect string
	moves  []string // records that change when this way is taken
}

// decision puts every way out side by side, one aspect to a row.
type decision struct {
	web      map[string]thing
	aspects  []string
	ways     []wayOut
	at       int
	onlyDiff bool
	taken    int // -1 until answered
	sure     bool
	why      input
	writing  bool
	note     string
	menu     fuzzyMenu
	frame    int
	clock    clock
	notice   toast
}

func newDecision() proto.Component {
	return newComponent(proto.KindRecord, "A decision to make",
		"One question, three ways out, compared row by row. Press d for only the differences and enter to decide; codex goes on at once.",
		&decision{web: workWeb(), taken: -1, menu: newFuzzyMenu(), why: newInput(""),
			aspects: []string{"Base", "Commits to move", "Conflicts", "Catch-up runs", "Ready", "Undo", "Done by"},
			ways: []wayOut{
				{"main", []string{"main", "14", "2 files", "Not included", "Tonight", "Easy", "codex"}, "codex moves 14 commits and fixes two files. #221 turns green tonight.", []string{"rebase", "pr221"}},
				{"catch-up branch", []string{"feat/catch-up", "14", "none", "Included", "After #221", "Easy", "codex"}, "Nothing to fix, but the scheduler then waits for #221.", []string{"rebase"}},
				{"start again", []string{"main", "3, squashed", "none", "Not included", "Tomorrow", "Hard", "codex"}, "codex writes three new commits. The old history is gone.", []string{"rebase", "pr221", "codex4"}},
			}})
}

func (d *decision) hints() []proto.Hint {
	switch {
	case d.menu.isOpen():
		return d.menu.hints()
	case d.writing:
		return keys("type", "your reason", "enter", "keep", "esc", "cancel")
	case d.sure:
		return keys("enter", "yes, decide", "esc", "not yet")
	case d.taken >= 0:
		return keys("u", "take it back", "w", "say why", "h/l", "look at the others", ".", "anything else")
	}
	diff := "only differences"
	if d.onlyDiff {
		diff = "every row"
	}
	return keys("h/l", "way to way", "enter", "decide", "d", diff, "w", "say why", ".", "anything else")
}

func (d *decision) handle(k keymap.Key) bool {
	switch {
	case d.menu.isOpen():
		if id := d.menu.handle(k); id != "" {
			d.act(id)
		}
		return true
	case d.writing:
		switch k.Name {
		case "esc":
			d.writing = false
		case "enter":
			d.note, d.writing = strings.TrimSpace(d.why.value()), false
		default:
			return d.why.handle(k)
		}
		return true
	case d.sure:
		d.sure = false
		if k.Name == "enter" {
			d.take()
		}
		return true
	}
	switch k.Name {
	case "l", "right", "tab":
		d.at = min(d.at+1, len(d.ways)-1)
	case "h", "left":
		d.at = max(d.at-1, 0)
	case "1", "2", "3":
		d.at = int(k.Rune - '1')
	case "d":
		d.onlyDiff = !d.onlyDiff
	case "w":
		d.writing = true
		d.why.set(d.note)
	case "enter":
		if d.taken == d.at {
			return true
		}
		// Only the way that cannot be undone asks twice.
		if d.ways[d.at].points[5] == "Hard" {
			d.sure = true
		} else {
			d.take()
		}
	case "u":
		if d.taken >= 0 {
			d.taken = -1
			d.notice.show("Open again; codex has stopped", 50)
		}
	case ".":
		d.menu.show("Which branch should the scheduler sit on?", d.actions())
	case "esc":
		return false
	default:
		return false
	}
	return true
}

func (d *decision) take() {
	d.taken = d.at
	d.notice.show("codex has your answer and went on", 50)
}

func (d *decision) actions() []menuItem {
	var out []menuItem
	for i, w := range d.ways {
		out = append(out, menuItem{id: fmt.Sprintf("way:%d", i), group: "decide", label: "Use " + w.name, key: fmt.Sprint(i + 1)})
	}
	out[2].label = "Start again on main"
	out[1].label = "Use the catch-up branch"
	return append(out,
		menuItem{id: "why", group: "change", label: "Say why", key: "w"},
		menuItem{id: "say:Asked codex for a fourth way", group: "ask", label: "Ask codex for another way"},
		menuItem{id: "say:Asked claude for a second opinion", group: "ask", label: "Ask claude what it would do"},
		menuItem{id: "say:It will come back tomorrow at 9:00", group: "later", label: "Ask me again tomorrow"})
}

func (d *decision) act(id string) {
	verb, arg, _ := strings.Cut(id, ":")
	switch verb {
	case "way":
		d.at = int(arg[0] - '0')
		if d.ways[d.at].points[5] == "Hard" {
			d.sure = true
			return
		}
		d.take()
	case "why":
		d.writing = true
		d.why.set(d.note)
	case "say":
		d.notice.show(arg, 50)
	}
}

func (d *decision) tick(now time.Time) bool {
	n := d.clock.steps(now, 80*time.Millisecond)
	if d.taken >= 0 {
		d.frame += n
		return d.notice.step(n) || n > 0
	}
	return d.notice.step(n)
}

func (d *decision) same(row int) bool {
	return !slices.ContainsFunc(d.ways, func(w wayOut) bool { return w.points[row] != d.ways[0].points[row] })
}

func (d *decision) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 16, p) {
		return
	}
	tall := c.h() >= 28
	heroH := 5
	if tall {
		heroH = 7
	}
	c.wash(0, 0, c.w(), heroH, p.Surface)
	edge := p.Amber
	if d.taken >= 0 {
		edge = p.Emerald
	}
	c.wash(0, 0, 1, heroH, edge)
	y := (heroH - 3) / 2
	c.spans(3, y, c.w()-5, tx("codex asks", p.Amber), tx("  for  ", p.Muted), tx(d.web["scheduler"].title, p.TextDim))
	c.put(3, y+1, c.w()-5, d.web["branch"].title, p.Text, bold)
	line := []span{tx("It has waited an hour and can do nothing else.", p.TextDim)}
	if d.taken >= 0 {
		line = []span{tx("● You chose "+d.ways[d.taken].name+".", p.Emerald)}
		if d.note != "" {
			line = append(line, tx("  “"+d.note+"”", p.TextDim))
		}
	} else if d.note != "" {
		line = []span{tx("Your thinking so far: ", p.Muted), tx(d.note, p.TextDim)}
	}
	c.spans(3, y+2, c.w()-5, line...)

	body := c.sub(2, heroH+1, c.w()-4, c.h()-heroH-3)
	used := 0
	if c.w() >= 76 {
		used = d.drawSide(body, tall, p)
	} else {
		used = d.drawOne(body, p)
	}
	d.drawEffect(body.sub(0, used+1, body.w(), body.h()-used-1), p)
	foot(c, d.hints(), p)
	if d.writing {
		c.wash(0, c.h()-2, c.w(), 1, p.SurfaceHi)
		x := c.text(2, c.h()-2, "Because ", p.TextDim)
		d.why.draw(c, x, c.h()-2, c.w()-x-2, "one line is enough", p)
	} else if n := d.notice.text(); n != "" {
		c.put(2, c.h()-2, c.w()-4, n, p.Emerald, 0)
	}
	if d.menu.isOpen() {
		d.menu.draw(c, c.w()/2-28, heroH, 56, p)
	}
}

func (d *decision) drawSide(c canvas, tall bool, p render.Palette) int {
	labelW, lead := 18, 5
	if c.w() < 100 {
		labelW, lead = 16, 4
	}
	w := (c.w() - labelW) / len(d.ways)
	step := 1
	if tall {
		step = 2
	}
	rows := []int{}
	for i := range d.aspects {
		if !d.onlyDiff || !d.same(i) {
			rows = append(rows, i)
		}
	}
	h := 3 + len(rows)*step
	for i, way := range d.ways {
		col := c.sub(labelW+i*w, 0, w-1, h)
		fg := p.TextDim
		if i == d.at {
			col.fill(p.SurfaceHi)
			col.vline(0, 0, h, '▌', p.Focus)
			fg = p.Text
		}
		mark := fmt.Sprintf("%-*d", lead-2, i+1)
		if i == d.taken {
			mark = "●" + strings.Repeat(" ", lead-3)
			fg = p.Emerald
		}
		col.spans(2, 1, col.w()-2, tx(mark, p.Muted), bo(way.name, fg))
		for j, r := range rows {
			v, vfg := way.points[r], p.TextDim
			if d.same(r) {
				vfg = p.Muted
			} else if i == d.at {
				vfg = p.Text
			}
			switch v {
			case "none", "Included", "Tonight", "Easy":
				vfg = p.Emerald
			case "Hard":
				vfg = p.Rose
			case "2 files", "After #221", "Tomorrow":
				vfg = p.Amber
			}
			col.put(lead, 3+j*step, col.w()-lead, v, vfg, 0)
		}
	}
	for j, r := range rows {
		c.put(1, 3+j*step, labelW-2, d.aspects[r], p.Muted, 0)
	}
	return h
}

// drawOne is the narrow form: the ways as a strip, one of them in full.
func (d *decision) drawOne(c canvas, p render.Palette) int {
	x := 1
	for i := range d.ways {
		fg, bg := p.TextDim, p.Surface
		if i == d.at {
			fg, bg = p.Text, p.FocusBg
		}
		x = c.pill(x, 0, fmt.Sprint(i+1), fg, bg, boldIf(i == d.at)) + 1
	}
	c.put(x+1, 0, c.w()-x-1, d.ways[d.at].name, p.Text, bold)
	y := 2
	for i, a := range d.aspects {
		if d.onlyDiff && d.same(i) {
			continue
		}
		c.put(1, y, 16, a, p.Muted, 0)
		c.put(18, y, c.w()-18, d.ways[d.at].points[i], p.Text, 0)
		y++
	}
	return y
}

// drawEffect says what the focused way does, and to which records.
func (d *decision) drawEffect(c canvas, p render.Palette) {
	way := d.ways[d.at]
	if d.sure {
		c.wash(0, 0, c.w(), 3, mix(p.Bg, p.Rose, 20))
		c.bold(2, 1, "This cannot be undone. Decide it anyway?", p.Text)
		return
	}
	head := "If you take this"
	if d.taken == d.at {
		head = "Happening now"
	}
	c.text(1, 0, head, p.Muted)
	c.put(1, 1, c.w()-2, way.effect, p.Text, 0)
	for i, id := range way.moves {
		t := d.web[id]
		if d.taken == d.at {
			c.spans(1, 3+i, c.w()-2, tx(spinner(d.frame)+" ", p.Cyan), tx(t.title, p.TextDim), tx("  "+t.kind, p.Muted))
			continue
		}
		c.spans(1, 3+i, c.w()-2, tx(workMark(t.state)+" ", workTone(t.state, p)), tx(t.title, p.TextDim), tx("  "+t.kind, p.Muted))
	}
}
