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

type property struct {
	name    string
	value   string
	saved   string
	options []string
	group   string
}

type revision struct {
	who  string
	what string
	when string
}

// taskRecord is one record with tabs, edited in place and saved as a whole.
type taskRecord struct {
	tab     int
	props   []property
	at      cursor
	entry   input
	editing bool
	problem string
	saving  int
	failed  bool
	tries   int
	log     []revision
	logAt   scroll
	leaving bool
	frame   int
	clock   clock
	notice  toast
}

var recordTabs = []string{"Details", "Brief", "History"}

const taskBrief = "A pane that asks a question while its turn ends must keep its waiting mark until someone answers.\n\nToday agent.done clears every state, so the question disappears from the inbox and the agent waits for nothing.\n\nDone when: the mark survives the end of a turn, an answer clears it, and a test covers both."

func newTaskRecord() proto.Component {
	set := func(group, name, value string, options ...string) property {
		return property{name: name, value: value, saved: value, options: options, group: group}
	}
	return newComponent(proto.KindRecord, "Task record",
		"Three tabs over one task. Edit any value in place, then save with ctrl+s; the first save fails, and your edits stay.",
		&taskRecord{entry: newInput(""), props: []property{
			set("Work", "Title", "Keep needs_input after a turn"),
			set("Work", "Status", "Doing", "Todo", "Doing", "Blocked", "In review", "Done"),
			set("Work", "Priority", "High", "Low", "Normal", "High"),
			set("Work", "Project", "bright", "bright", "matomeru", "ochazuke"),
			set("Agent", "Assigned to", "1 claude", "Nobody", "1 claude", "4 codex", "7 gemini"),
			set("Agent", "Branch", "fix/needs-input"),
			set("Agent", "Cost limit", "$2.00"),
			set("Dates", "Due", "Wed 23 Dec"),
		}, log: []revision{
			{"1 claude", "opened #222 Keep a waiting question", "2h ago"},
			{"You", "Priority from Normal to High", "3h ago"},
			{"1 claude", "Status from Todo to Doing", "3h ago"},
			{"You", "assigned it to 1 claude", "3h ago"},
			{"You", "wrote the brief", "yesterday"},
			{"You", "created the task", "yesterday"},
		}})
}

func (r *taskRecord) changed() int {
	n := 0
	for _, p := range r.props {
		if p.value != p.saved {
			n++
		}
	}
	return n
}

func (r *taskRecord) hints() []proto.Hint {
	switch {
	case r.leaving:
		return keys("c", "continue", "d", "discard", "esc", "leave it as a draft")
	case r.editing && r.props[r.at.at()].options != nil:
		return keys("left/right", "change", "enter", "keep", "esc", "cancel")
	case r.editing:
		return keys("type", "edit", "enter", "keep", "esc", "cancel")
	}
	out := keys("1-3", "tab")
	switch r.tab {
	case 0:
		out = append(out, keys("j/k", "move", "e", "edit", "u", "undo this")...)
	default:
		out = append(out, keys("j/k", "scroll")...)
	}
	if r.changed() > 0 {
		out = append(keys("ctrl+s", "save"), out...)
		out = append(out, keys("esc", "discard")...)
	}
	return out
}

func (r *taskRecord) handle(k keymap.Key) bool {
	switch {
	case r.saving > 0 && k.Name != "esc":
		return true
	case r.leaving:
		if k.Name == "d" {
			for i := range r.props {
				r.props[i].value = r.props[i].saved
			}
			r.failed = false
		}
		r.leaving = false
		return k.Name != "esc"
	case r.editing:
		return r.edit(k)
	}
	switch k.Name {
	case "1", "2", "3":
		r.tab = int(k.Rune - '1')
	case "tab", "l", "right":
		r.tab = (r.tab + 1) % len(recordTabs)
	case "backtab", "h", "left":
		r.tab = (r.tab + len(recordTabs) - 1) % len(recordTabs)
	case "e", "enter":
		if r.tab == 0 {
			r.editing, r.problem = true, ""
			r.entry.set(r.props[r.at.at()].value)
		}
	case "u":
		if r.tab == 0 {
			r.props[r.at.at()].value = r.props[r.at.at()].saved
		}
	case "ctrl+s":
		if r.changed() > 0 {
			r.saving, r.failed = 14, false
		}
	case "esc":
		if r.saving > 0 {
			r.saving = 0
			return true
		}
		if r.changed() == 0 {
			return false
		}
		r.leaving = true
	default:
		if r.tab == 0 {
			return r.at.move(k, len(r.props))
		}
		return r.logAt.move(k)
	}
	return true
}

func (r *taskRecord) edit(k keymap.Key) bool {
	f := &r.props[r.at.at()]
	if f.options != nil {
		i := slices.Index(f.options, r.entry.value())
		switch k.Name {
		case "right", "l", "down", "j", "space":
			r.entry.set(f.options[(i+1)%len(f.options)])
		case "left", "h", "up", "k":
			r.entry.set(f.options[(i+len(f.options)-1)%len(f.options)])
		case "enter":
			f.value, r.editing = r.entry.value(), false
		case "esc":
			r.editing = false
		default:
			return false
		}
		return true
	}
	switch k.Name {
	case "esc":
		r.editing = false
	case "enter":
		v := strings.TrimSpace(r.entry.value())
		var n float64
		switch {
		case v == "":
			r.problem = f.name + " cannot be empty"
		case f.name == "Branch" && strings.Contains(v, " "):
			r.problem = "A branch name has no spaces"
		case f.name == "Cost limit":
			if _, err := fmt.Sscanf(strings.TrimPrefix(v, "$"), "%f", &n); err != nil || n <= 0 {
				r.problem = "Write an amount, such as $2.00"
				return true
			}
			f.value, r.editing = fmt.Sprintf("$%.2f", n), false
		default:
			f.value, r.editing = v, false
		}
	default:
		r.problem = ""
		return r.entry.handle(k)
	}
	return true
}

func (r *taskRecord) tick(now time.Time) bool {
	n := r.clock.steps(now, 80*time.Millisecond)
	changed := r.notice.step(n)
	if n == 0 || r.saving == 0 {
		return changed
	}
	r.frame += n
	if r.saving = max(r.saving-n, 0); r.saving > 0 {
		return true
	}
	if r.tries++; r.tries == 1 {
		r.failed = true
		return true
	}
	for i := range r.props {
		f := &r.props[i]
		if f.value != f.saved {
			r.log = append([]revision{{"You", f.name + " from " + f.saved + " to " + f.value, "now"}}, r.log...)
			f.saved = f.value
		}
	}
	r.notice.show("✓ Saved", 40)
	return true
}

func (r *taskRecord) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 14, p) {
		return
	}
	state := []span{tx("● ", p.Emerald), tx("Saved", p.TextDim)}
	switch n := r.changed(); {
	case r.saving > 0:
		state = []span{tx(spinner(r.frame)+" ", p.Blue), tx("Saving", p.Text)}
	case r.failed:
		state = []span{tx("✗ ", p.Rose), tx("Not saved", p.Text)}
	case n == 1:
		state = []span{tx("○ ", p.Blue), tx("1 change", p.Text)}
	case n > 1:
		state = []span{tx("○ ", p.Blue), tx(fmt.Sprintf("%d changes", n), p.Text)}
	case r.notice.text() != "":
		state = []span{tx(r.notice.text(), p.Emerald)}
	}
	body := screenFrame(c, []span{tx("Tasks", p.TextDim), tx("  ›  ", p.Muted), bo(r.props[0].value, p.Text)}, "", state, nil, r.hints(), p)
	x := 0
	for i, name := range recordTabs {
		fg := p.Muted
		if i == r.tab {
			fg = p.Text
			body.hline(x, 1, width(name), '━', p.Blue)
		}
		body.put(x, 0, 12, name, fg, boldIf(i == r.tab))
		x += width(name) + 4
	}
	page := body.sub(0, 3, min(body.w(), 84), body.h()-3)
	if r.failed {
		page.wash(0, 0, page.w(), 1, mix(p.Bg, p.Rose, 18))
		page.spans(1, 0, page.w()-2, tx("The daemon did not answer. ", p.Text), tx("Your edits are safe; ctrl+s tries again.", p.TextDim))
		page = page.sub(0, 2, page.w(), page.h()-2)
	}
	switch r.tab {
	case 0:
		r.drawProps(page, p)
	case 1:
		var lines []string
		for _, l := range strings.Split(taskBrief, "\n") {
			lines = append(lines, wrap(l, min(page.w(), 72))...)
		}
		from, to := r.logAt.window(len(lines), page.h())
		for y, l := range lines[from:to] {
			page.text(0, y, l, p.TextDim)
		}
	case 2:
		from, to := r.logAt.window(len(r.log), page.h())
		for y, e := range r.log[from:to] {
			page.put(0, y, 10, e.who, p.Text, 0)
			page.put(12, y, page.w()-24, e.what, p.TextDim, 0)
			page.right(page.w(), y, tx(e.when, p.Muted))
		}
	}
	if r.leaving {
		in := modal(c, 52, 7, "Discard your changes?", p.Border, p)
		in.text(0, 0, "Discarding goes back to what was saved.", p.TextDim)
		in.spans(0, 2, in.w(), bo("c", p.Text), tx(" continue   ", p.TextDim), bo("d", p.Rose), tx(" discard   ", p.TextDim), bo("esc", p.Text), tx(" keep a draft", p.TextDim))
	}
}

func (r *taskRecord) drawProps(c canvas, p render.Palette) {
	roomy := c.h() >= len(r.props)+8
	y, group := 0, ""
	for i, f := range r.props {
		if f.group != group {
			if group != "" {
				y++
			}
			group = f.group
			if roomy {
				c.text(0, y, strings.ToUpper(group), p.Muted)
				y++
			}
		}
		row := c.sub(0, y, c.w(), 1)
		here := i == r.at.at()
		if here {
			row.fill(p.FocusBg)
			row.cell(0, 0, '▸', p.Focus, 0)
		}
		row.put(2, 0, 14, f.name, p.TextDim, 0)
		switch {
		case here && r.editing && f.options != nil:
			x := 17
			for _, o := range f.options {
				if o == r.entry.value() {
					x = row.pill(x, 0, o, p.Bg, p.Blue, bold) + 1
				} else {
					x = row.text(x+1, 0, o, p.TextDim) + 2
				}
			}
		case here && r.editing:
			r.entry.draw(row, 18, 0, row.w()-19, "", p)
		default:
			x := row.put(18, 0, row.w()-34, f.value, p.Text, 0)
			if f.value != f.saved {
				row.put(x+2, 0, row.w()-x-3, "was "+f.saved, p.Blue, 0)
			}
		}
		y++
		if here && r.editing && r.problem != "" {
			c.spans(18, y, c.w()-18, tx("✗ "+r.problem, p.Rose))
			y++
		}
	}
}
