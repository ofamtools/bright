package opus

import (
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

const (
	benchStatus = iota
	benchPanes
	benchTasks
	benchPulls
	benchTrees
)

// benchChange is one reversible action, so that undo can name what it takes back.
type benchChange struct {
	panel  int
	index  int
	before benchItem
	after  *benchItem // nil when the item was removed
	label  string
}

// workbench is a lazygit-shaped page: five numbered panels, one main view, a command log.
type workbench struct {
	panels  []benchPanel
	at      []cursor
	focus   int
	tab     int
	text    scroll
	reading bool
	undo    []benchChange
	redo    []benchChange
	log     []string
	confirm string
	pending func()
	help    bool
}

func newWorkbench() proto.Component {
	data := benchData()
	return newComponent(proto.KindPage, "Workbench",
		"The lazygit shape for bright: number keys jump to a panel, letters act on its row, and z undoes.",
		&workbench{panels: data, at: make([]cursor, len(data)), focus: benchPanes, log: []string{"bright daemon status", "bright pane list"}})
}

func (b *workbench) item() *benchItem {
	items := b.panels[b.focus].items
	if len(items) == 0 {
		return nil
	}
	b.at[b.focus].clamp(len(items))
	return &items[b.at[b.focus].at()]
}

func (b *workbench) hints() []proto.Hint {
	switch {
	case b.help:
		return keys("esc", "close help")
	case b.pending != nil:
		return keys("y", "do it", "n", "cancel")
	case b.reading:
		return keys("j/k", "scroll", "[/]", "tab", "esc", "back to panel")
	}
	out := keys("j/k", "move", "1/2/3/4/5", "panel")
	if it := b.item(); it != nil {
		switch b.focus {
		case benchPanes:
			out = append(out, keys("s", "stop or start")...)
		case benchTasks:
			out = append(out, keys("space", "next state")...)
		case benchPulls:
			out = append(out, keys("a", "approve", "m", "merge")...)
		case benchTrees:
			out = append(out, keys("d", "delete")...)
		}
	}
	if len(b.panels[b.focus].tabs) > 1 {
		out = append(out, keys("[/]", "tab")...)
	}
	out = append(out, keys("enter", "read")...)
	if len(b.undo) > 0 {
		out = append(out, keys("z", "undo")...)
	}
	return append(out, keys("?", "help")...)
}

func (b *workbench) handle(k keymap.Key) bool {
	if b.help {
		if k.Name == "esc" || k.Name == "?" || k.Name == "q" {
			b.help = false
		}
		return true
	}
	if b.pending != nil {
		do := b.pending
		switch k.Name {
		case "y":
			b.pending = nil
			do()
		case "n", "enter", "esc":
			b.pending = nil
		}
		return true
	}
	if b.switchView(k) {
		return true
	}
	if b.reading {
		if k.Name == "esc" || k.Name == "h" || k.Name == "left" {
			b.reading = false
			return true
		}
		return b.text.move(k)
	}
	if b.at[b.focus].move(k, len(b.panels[b.focus].items)) {
		b.text.reset()
		return true
	}
	return b.act(k)
}

func (b *workbench) switchView(k keymap.Key) bool {
	tabs := len(b.panels[b.focus].tabs)
	switch k.Name {
	case "1", "2", "3", "4", "5":
		b.jump(int(k.Rune - '1'))
	case "tab":
		b.jump((b.focus + 1) % len(b.panels))
	case "backtab":
		b.jump((b.focus + len(b.panels) - 1) % len(b.panels))
	case "]":
		b.tab = (b.tab + 1) % tabs
		b.text.reset()
	case "[":
		b.tab = (b.tab + tabs - 1) % tabs
		b.text.reset()
	case "?":
		b.help = true
	case "z":
		b.revert()
	case "Z":
		b.repeat()
	default:
		return false
	}
	return true
}

func (b *workbench) jump(i int) {
	b.focus, b.tab, b.reading = i, 0, false
	b.text.reset()
}

func (b *workbench) act(k keymap.Key) bool {
	it := b.item()
	if it == nil {
		return false
	}
	switch {
	case k.Name == "enter", k.Name == "l", k.Name == "right":
		b.reading = true
	case k.Name == "s" && b.focus == benchPanes:
		if it.state == "idle" || it.state == "done" {
			b.change("working", "bright pane start "+it.name[:1])
		} else {
			b.change("idle", "bright pane stop "+it.name[:1])
		}
	case k.Name == "space" && b.focus == benchTasks:
		order := []string{"todo", "doing", "blocked", "done"}
		to := next(order, it.state)
		b.change(to, "bright task set --state "+to)
	case k.Name == "a" && b.focus == benchPulls:
		b.approve(it)
	case k.Name == "m" && b.focus == benchPulls:
		b.merge(it)
	case k.Name == "d" && b.focus == benchTrees:
		b.remove(it)
	default:
		return false
	}
	return true
}

func (b *workbench) approve(it *benchItem) {
	if it.state == "failing" {
		b.say("! " + it.name[:4] + " has a failing check; not approved")
		return
	}
	if it.state == "in review" {
		b.change("approved", "gh pr review "+it.name[1:4]+" --approve")
	}
}

func (b *workbench) merge(it *benchItem) {
	if it.state != "approved" {
		b.say("! " + it.name[:4] + " is " + it.state + "; approve it before merging")
		return
	}
	b.ask("Merge "+it.name+"?", func() { b.change("merged", "gh pr merge "+it.name[1:4]+" --squash") })
}

func (b *workbench) remove(it *benchItem) {
	name := it.name
	question := "Delete worktree " + name + "?"
	if it.state == "dirty" {
		question = "Delete " + name + " and its 2 uncommitted files?"
	}
	b.ask(question, func() {
		i := b.at[b.focus].at()
		b.apply(benchChange{panel: b.focus, index: i, before: b.panels[b.focus].items[i], label: "git worktree remove " + name})
	})
}

func (b *workbench) ask(question string, do func()) { b.confirm, b.pending = question, do }
func (b *workbench) say(s string)                   { b.log = append(b.log, s) }

func (b *workbench) change(state, label string) {
	i := b.at[b.focus].at()
	after := b.panels[b.focus].items[i]
	before := after
	after.state = state
	b.apply(benchChange{b.focus, i, before, &after, label})
}

func (b *workbench) apply(c benchChange) {
	b.do(c)
	b.undo, b.redo = append(b.undo, c), nil
}

func (b *workbench) do(c benchChange) {
	items := &b.panels[c.panel].items
	if c.after == nil {
		*items = slices.Delete(slices.Clone(*items), c.index, c.index+1)
	} else {
		(*items)[c.index] = *c.after
	}
	b.say(c.label)
}

func (b *workbench) revert() {
	if len(b.undo) == 0 {
		b.say("! nothing to undo")
		return
	}
	c := b.undo[len(b.undo)-1]
	b.undo, b.redo = b.undo[:len(b.undo)-1], append(b.redo, c)
	items := &b.panels[c.panel].items
	if c.after == nil {
		*items = slices.Insert(slices.Clone(*items), c.index, c.before)
	} else {
		(*items)[c.index] = c.before
	}
	b.say("undo: " + c.label)
}

func (b *workbench) repeat() {
	if len(b.redo) == 0 {
		b.say("! nothing to redo")
		return
	}
	c := b.redo[len(b.redo)-1]
	b.redo, b.undo = b.redo[:len(b.redo)-1], append(b.undo, c)
	b.do(c)
}

func (b *workbench) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 10, p) {
		return
	}
	body := c.sub(0, 0, c.w(), c.h()-1)
	if c.w() < 76 {
		b.drawNarrow(body, p)
	} else {
		left := min(max(c.w()*3/10, 32), 42)
		b.drawPanels(body.sub(0, 0, left, body.h()), p)
		logH := 5
		if c.h() < 28 {
			logH = 4
		}
		b.drawMain(body.sub(left, 0, body.w()-left, body.h()-logH), p)
		b.drawLog(body.sub(left, body.h()-logH, body.w()-left, logH), p)
	}
	footer(c, c.h()-1, b.hints(), p)
	switch {
	case b.pending != nil:
		in := modal(c, 58, 7, "Confirm", p.Amber, p)
		in.put(0, 0, in.w(), b.confirm, p.Text, bold)
		in.spans(0, 2, in.w(), bo("y", p.Accent), tx(" do it   ", p.TextDim), bo("n", p.Accent), tx(" cancel (Enter)   ", p.TextDim), bo("z", p.Accent), tx(" undoes it later", p.TextDim))
	case b.help:
		b.drawHelp(c, p)
	}
}

func (b *workbench) drawHelp(c canvas, p render.Palette) {
	in := modal(c, 64, 19, "Keys", p.Border, p)
	y := 0
	for _, group := range [][]string{
		{"Everywhere", "1–5, tab", "go to a panel", "[ ]", "switch the main tab", "enter", "read the main view", "z Z", "undo, redo"},
		{"Panes", "s", "stop or start"},
		{"Tasks", "space", "next state"},
		{"Pull requests", "a", "approve", "m", "merge, once approved"},
		{"Worktrees", "d", "delete"},
	} {
		in.bold(0, y, group[0], p.Text)
		for i := 1; i < len(group); i += 2 {
			in.text(18, y, group[i], p.Accent)
			in.text(28, y, group[i+1], p.TextDim)
			y++
		}
		y++
	}
}

// drawPanels stacks the five panels; short screens give the focused one the room.
func (b *workbench) drawPanels(c canvas, p render.Palette) {
	heights := []int{3, 0, 0, 0, 0}
	room := c.h() - 3
	need := 0
	for i, panel := range b.panels[1:] {
		heights[i+1] = len(panel.items) + 2
		need += heights[i+1]
	}
	if need > room {
		for i := range heights[1:] {
			heights[i+1] = 3
		}
		big := max(b.focus, 1)
		heights[big] = max(room-9, 3)
	} else {
		heights[4] += room - need
	}
	y := 0
	for i, panel := range b.panels {
		b.drawPanel(c.sub(0, y, c.w(), heights[i]), i, panel, p)
		y += heights[i]
	}
}

func (b *workbench) drawPanel(c canvas, i int, panel benchPanel, p render.Palette) {
	focused := i == b.focus && !b.reading
	note := ""
	if n := len(panel.items); c.h()-2 < n {
		note = fmt.Sprintf("%d/%d", b.at[i].at()+1, n)
	}
	in := pane(c, fmt.Sprintf("%d %s", i+1, panel.title), note, focused, p)
	if len(panel.items) == 0 {
		in.text(0, 0, "Nothing here. z undoes the last action.", p.Muted)
		return
	}
	from, to := b.at[i].window(len(panel.items), in.h())
	for y, it := range panel.items[from:to] {
		row := in.sub(0, y, in.w(), 1)
		fg := p.TextDim
		if from+y == b.at[i].at() && i == b.focus {
			c.wash(1, y+1, c.w()-2, 1, p.SurfaceHi)
			if focused {
				c.wash(1, y+1, c.w()-2, 1, p.FocusBg)
			}
			fg = p.Text
		}
		x := row.right(row.w(), 0, tx(it.state, stateColor(it.state, p)))
		row.put(0, 0, x-2, it.name, fg, 0)
	}
}

func (b *workbench) drawMain(c canvas, p render.Palette) {
	panel := b.panels[b.focus]
	it := b.item()
	if it == nil {
		pane(c, panel.title, "", b.reading, p)
		return
	}
	lines := it.tabs[b.tab]
	in := pane(c, "", "", b.reading, p)
	x := 2
	for i, t := range panel.tabs {
		fg, attr := p.Muted, boldIf(false)
		if i == b.tab {
			fg, attr = p.Text, underline|bold
		}
		c.text(x, 0, " ", p.Muted)
		x = c.put(x+1, 0, 20, t, fg, attr)
		x = c.text(x, 0, " ", p.Muted) + 1
	}
	in.put(0, 1, in.w()-14, it.name, p.Text, bold)
	in.right(in.w(), 1, tx(it.state, stateColor(it.state, p)))
	text := in.sub(0, 3, in.w(), in.h()-3)
	from, to := b.text.window(len(lines), text.h())
	for y, l := range lines[from:to] {
		text.spans(0, y, text.w(), rich(l, p)...)
	}
}

func (b *workbench) drawLog(c canvas, p render.Palette) {
	in := pane(c, "Commands bright ran", "", false, p)
	lines := b.log[max(len(b.log)-in.h(), 0):]
	for y, l := range lines {
		if l[0] == '!' {
			in.spans(0, y, in.w(), rich(l, p)...)
			continue
		}
		in.put(0, y, in.w(), l, p.Muted, 0)
	}
}

// drawNarrow shows one panel at a time, with the others as numbered tabs.
func (b *workbench) drawNarrow(c canvas, p render.Palette) {
	x := 1
	for i, panel := range b.panels {
		label := fmt.Sprint(i + 1)
		fg, attr := p.Muted, boldIf(false)
		if i == b.focus {
			label += " " + panel.title
			fg, attr = p.Text, bold|underline
		}
		x = c.put(x, 0, 20, label, fg, attr) + 2
	}
	rest := c.sub(0, 1, c.w(), c.h()-1)
	if b.reading {
		b.drawMain(rest, p)
		return
	}
	b.drawPanel(rest, b.focus, b.panels[b.focus], p)
}
