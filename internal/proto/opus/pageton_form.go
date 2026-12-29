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

type field struct {
	label   string
	note    string // "required", "optional"
	kind    string // text, area, select, radio, check
	text    input
	options []string
	chosen  int
	on      bool
	problem string
}

// taskForm is a full-page form: labels above fields, errors below them, one explicit save.
type taskForm struct {
	fields []field
	at     int
	open   bool // the select list is open
	hover  cursor
	find   string
	off    int
	asking bool
	saving int
	saved  string
	frame  int
	clock  clock
}

func newTaskForm() proto.Component {
	return newComponent(proto.KindForm, "New task",
		"Labels above, errors below, one explicit save. Try ctrl+s on the empty form, or type in the open project list to narrow it.",
		(&taskForm{}).blank())
}

func (f *taskForm) blank() *taskForm {
	f.fields = []field{
		{label: "Title", note: "required", kind: "text", text: newInput("")},
		{label: "Project", note: "required", kind: "select", text: newInput(""), options: []string{"bright", "matomeru", "ochazuke", "oden", "nabe", "o-dotfiles"}, chosen: -1},
		{label: "Brief", note: "optional", kind: "area", text: newInput("")},
		{label: "Priority", kind: "radio", text: newInput(""), options: []string{"Low", "Normal", "High"}, chosen: 1},
		{label: "Labels", note: "optional, separated by commas", kind: "text", text: newInput("")},
		{label: "Start an agent on it now", kind: "check", text: newInput("")},
	}
	f.at, f.off = 0, 0
	return f
}

func (f *taskForm) dirty() bool {
	return f.fields[1].chosen >= 0 || f.fields[3].chosen != 1 || f.fields[5].on ||
		slices.ContainsFunc(f.fields, func(x field) bool { return !x.text.empty() })
}

func (f *taskForm) choices() []string {
	var out []string
	for _, o := range f.fields[f.at].options {
		if contains(f.find, o) {
			out = append(out, o)
		}
	}
	return out
}

func (f *taskForm) hints() []proto.Hint {
	switch {
	case f.saving > 0:
		return keys("esc", "stop")
	case f.asking:
		return keys("c", "continue", "d", "discard", "esc", "leave it as a draft")
	case f.saved != "":
		return keys("n", "another task", "esc", "back")
	case f.open:
		return keys("type", "narrow", "up/down", "move", "enter", "choose", "esc", "close")
	}
	var out []proto.Hint
	switch f.fields[f.at].kind {
	case "select":
		out = keys("enter", "open list")
	case "radio":
		out = keys("left/right", "choose")
	case "check":
		out = keys("space", "turn on or off")
	case "area":
		out = keys("type", "write", "enter", "new line")
	default:
		out = keys("type", "write")
	}
	out = append(out, keys("tab", "next", "ctrl+s", "create")...)
	if f.dirty() {
		out = append(out, keys("esc", "cancel")...)
	}
	return out
}

func (f *taskForm) handle(k keymap.Key) bool {
	switch {
	case f.saving > 0:
		if k.Name == "esc" {
			f.saving = 0
		}
		return true
	case f.asking:
		if k.Name == "d" {
			f.blank()
		}
		f.asking = false
		return k.Name != "esc"
	case f.saved != "":
		if k.Name == "n" || k.Name == "esc" || k.Name == "enter" {
			f.saved = ""
			f.blank()
			return true
		}
		return false
	case f.open:
		return f.pick(k)
	}
	x := &f.fields[f.at]
	switch k.Name {
	case "tab":
		f.leave(1)
		return true
	case "backtab":
		f.leave(-1)
		return true
	case "ctrl+s":
		f.submit()
		return true
	case "esc":
		if !f.dirty() {
			return false
		}
		f.asking = true
		return true
	}
	switch x.kind {
	case "select":
		if k.Name == "enter" || k.Name == "space" || k.Name == "down" {
			f.open, f.find = true, ""
			f.hover.set(x.chosen)
			return true
		}
	case "radio":
		switch k.Name {
		case "left", "h":
			x.chosen = max(x.chosen-1, 0)
			return true
		case "right", "l", "space":
			x.chosen = min(x.chosen+1, len(x.options)-1)
			return true
		}
	case "check":
		if k.Name == "space" || k.Name == "enter" {
			x.on = !x.on
			return true
		}
	case "area":
		if k.Name == "enter" {
			x.text.newline()
			return true
		}
		return x.text.handle(k)
	default:
		if k.Name == "enter" {
			f.leave(1)
			return true
		}
		x.problem = ""
		return x.text.handle(k)
	}
	if k.Name == "down" || k.Name == "enter" {
		f.leave(1)
		return true
	}
	if k.Name == "up" {
		f.leave(-1)
		return true
	}
	return false
}

func (f *taskForm) pick(k keymap.Key) bool {
	list := f.choices()
	x := &f.fields[f.at]
	switch {
	case k.Name == "esc":
		f.open = false
	case k.Name == "enter":
		if len(list) > 0 {
			f.hover.clamp(len(list))
			x.chosen, x.problem = slices.Index(x.options, list[f.hover.at()]), ""
			f.open = false
		}
	case f.hover.arrows(k, len(list)):
	case k.Name == "backspace":
		if r := []rune(f.find); len(r) > 0 {
			f.find = string(r[:len(r)-1])
		}
	case k.Rune >= ' ' && len([]rune(k.Name)) == 1:
		f.find += string(k.Rune)
		f.hover.set(0)
	default:
		return false
	}
	return true
}

func (f *taskForm) leave(dir int) {
	f.check(f.at)
	f.at = (f.at + dir + len(f.fields)) % len(f.fields)
}

func (f *taskForm) check(i int) bool {
	x := &f.fields[i]
	x.problem = ""
	switch {
	case x.label == "Title" && x.text.empty():
		x.problem = "Give the task a title"
	case x.label == "Title" && len([]rune(x.text.value())) < 4:
		x.problem = "Use a few more words, so an agent can tell what it is"
	case x.label == "Project" && x.chosen < 0:
		x.problem = "Choose the project it belongs to"
	}
	return x.problem == ""
}

func (f *taskForm) submit() {
	first := -1
	for i := range f.fields {
		if !f.check(i) && first < 0 {
			first = i
		}
	}
	if first >= 0 {
		f.at = first
		return
	}
	f.saving = 14
}

func (f *taskForm) tick(now time.Time) bool {
	n := f.clock.steps(now, 80*time.Millisecond)
	if n == 0 || f.saving == 0 {
		return false
	}
	f.frame += n
	if f.saving = max(f.saving-n, 0); f.saving == 0 {
		f.saved = strings.TrimSpace(f.fields[0].text.value())
	}
	return true
}

func (f *taskForm) height(i int) int {
	x := f.fields[i]
	h := map[string]int{"text": 5, "select": 5, "area": 7, "radio": 3, "check": 2}[x.kind]
	if x.problem != "" {
		return h + 1
	}
	return h
}

func (f *taskForm) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 12, p) {
		return
	}
	bad := 0
	for _, x := range f.fields {
		if x.problem != "" {
			bad++
		}
	}
	state := []span{tx("○ ", p.Muted), tx("Not created yet", p.TextDim)}
	switch {
	case f.saving > 0:
		state = []span{tx(spinner(f.frame)+" ", p.Blue), tx("Creating", p.Text)}
	case f.saved != "":
		state = []span{tx("✓ ", p.Emerald), tx("Created", p.Text)}
	case bad == 1:
		state = []span{tx("✗ ", p.Rose), tx("1 field to fix", p.Text)}
	case bad > 1:
		state = []span{tx("✗ ", p.Rose), tx(fmt.Sprintf("%d fields to fix", bad), p.Text)}
	}
	body := screenFrame(c, []span{tx("Tasks", p.TextDim), tx("  ›  ", p.Muted), bo("New task", p.Text)}, "", state, nil, f.hints(), p)
	if f.saved != "" {
		blank(body, "“"+f.saved+"” is ready", "It is first in "+f.fields[1].options[f.fields[1].chosen]+". Press n to write another.", p)
		return
	}
	w := min(body.w()-1, 72)
	total, top, end := 0, 0, 0
	for i := range f.fields {
		if i == f.at {
			top, end = total, total+f.height(i)
		}
		total += f.height(i)
	}
	if f.open {
		end += 5
	}
	// Keep the whole active field in view.
	f.off = min(f.off, top)
	f.off = max(f.off, end-body.h())
	f.off = max(min(f.off, max(total, end)-body.h()), 0)
	y := -f.off
	list := 0
	for i := range f.fields {
		if y >= 0 && y+f.height(i)-1 <= body.h() {
			f.drawField(body.sub(0, y, w, f.height(i)), i, p)
		}
		if i == f.at {
			list = y + 4
		}
		y += f.height(i)
	}
	body.scrollbar(body.w()-1, f.off, body.h(), total, p.Muted, p.Surface)
	if f.open {
		f.drawList(body.sub(1, list, w-2, body.h()-list), p)
	}
	if f.saving > 0 {
		body.dim(p.Bg, 50)
	}
	if f.asking {
		in := modal(c, 52, 7, "Discard this task?", p.Border, p)
		in.text(0, 0, "It is not created yet.", p.TextDim)
		in.spans(0, 2, in.w(), bo("c", p.Text), tx(" continue   ", p.TextDim), bo("d", p.Rose), tx(" discard   ", p.TextDim), bo("esc", p.Text), tx(" keep a draft", p.TextDim))
	}
}

func (f *taskForm) drawField(c canvas, i int, p render.Palette) {
	x := f.fields[i]
	here := i == f.at && !f.asking && f.saving == 0
	fg := p.TextDim
	if here {
		fg = p.Text
	}
	if x.kind == "check" {
		mark := "[ ]"
		if x.on {
			mark = "[x]"
		}
		if here {
			c.wash(0, 0, c.w(), 1, p.FocusBg)
		}
		c.spans(1, 0, c.w()-1, tx(mark+" ", p.Blue), span{x.label, fg, boldIf(here)})
		return
	}
	c.spans(1, 0, c.w()-1, span{x.label, fg, boldIf(here)}, tx("  "+x.note, p.Muted))
	if x.kind == "radio" {
		at := 1
		for j, o := range x.options {
			mark, ofg := "○ ", p.TextDim
			if j == x.chosen {
				mark, ofg = "● ", p.Text
			}
			if here && j == x.chosen {
				c.wash(at-1, 1, width(o)+4, 1, p.FocusBg)
			}
			at = c.spans(at, 1, 20, tx(mark, p.Blue), tx(o, ofg)) + 4
		}
		return
	}
	edge := p.Border
	if x.problem != "" {
		edge = p.Rose
	}
	if here {
		edge = p.Focus
	}
	h := 3
	if x.kind == "area" {
		h = 5
	}
	in := c.sub(0, 1, c.w(), h).frame(edge)
	in = in.sub(1, 0, in.w()-2, in.h())
	field := in
	if !here {
		field = in.quiet()
	}
	switch x.kind {
	case "area":
		x.text.drawArea(field, "What should be true when it is done?", p)
	case "select":
		value, vfg := "Choose a project", p.Muted
		if x.chosen >= 0 {
			value, vfg = x.options[x.chosen], p.Text
		}
		if here && f.open && f.find != "" {
			value, vfg = f.find, p.Text
		}
		in.text(0, 0, value, vfg)
		in.right(in.w(), 0, tx("▾", p.TextDim))
	default:
		x.text.draw(field, 0, 0, in.w(), map[string]string{"Title": "Rebase the scheduler branch", "Labels": "bug, daemon"}[x.label], p)
	}
	if x.problem != "" {
		c.spans(1, h+1, c.w()-1, tx("✗ "+x.problem, p.Rose))
	}
}

func (f *taskForm) drawList(c canvas, p render.Palette) {
	list := f.choices()
	f.hover.clamp(len(list))
	h := min(max(len(list), 1), c.h())
	c.wash(0, 0, c.w(), h, p.SurfaceHi)
	if len(list) == 0 {
		c.text(1, 0, "No project matches “"+f.find+"”", p.TextDim)
		return
	}
	from, to := f.hover.window(len(list), h)
	for y, o := range list[from:to] {
		row := c.sub(0, y, c.w(), 1)
		if from+y == f.hover.at() {
			row.fill(p.FocusBg)
			row.cell(0, 0, '▸', p.Focus, 0)
		}
		row.text(2, 0, o, p.Text)
	}
}
