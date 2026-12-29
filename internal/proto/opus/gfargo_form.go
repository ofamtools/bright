package opus

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// question is one field of a stepped form. A field with options is a choice.
type question struct {
	key     string
	label   string
	help    string
	options []string
	pick    int
	text    input
	check   func(string) string
	when    func(f *stepForm) bool // nil means always shown
	touched bool                   // validated once, so errors may show while typing
}

// stepForm is a huh-shaped form: a few questions per step, checked when you leave a field.
type stepForm struct {
	steps    []string
	fields   [][]question
	step     int
	at       int
	dirty    bool
	quitting bool
	saved    bool
}

func oneOf(what string) func(string) string {
	return func(s string) string {
		if strings.TrimSpace(s) == "" {
			return what
		}
		return ""
	}
}

func checkTime(s string) string {
	h, m, ok := strings.Cut(s, ":")
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 || len(m) != 2 {
		return "Use a 24-hour time such as 02:00."
	}
	return ""
}

func checkMoney(s string) string {
	v, err := strconv.ParseFloat(strings.TrimPrefix(s, "$"), 64)
	switch {
	case err != nil || v <= 0:
		return "Use an amount such as 0.75."
	case v > 10:
		return "That is over the daily budget of $10.00."
	}
	return ""
}

func freshSchedule() [][]question {
	repeats := func(kinds ...string) func(*stepForm) bool {
		return func(f *stepForm) bool { return slices.Contains(kinds, f.answer("repeat")) }
	}
	return [][]question{
		{
			{key: "pipeline", label: "Which pipeline?", options: []string{"nightly-triage", "pr-review", "worktree-cleanup", "docs-refresh", "release-notes"}},
			{key: "name", label: "Name this schedule", help: "Shown in notifications.", text: newInput(""), check: oneOf("Give it a name so you can find it later.")},
		},
		{
			{key: "repeat", label: "When should it run?", options: []string{"every day", "every week", "after an event"}},
			{key: "day", label: "On which day?", options: []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday"}, when: repeats("every week")},
			{key: "time", label: "At what time?", help: "24-hour, in your time zone.", text: newInput("02:00"), check: checkTime, when: repeats("every day", "every week")},
			{key: "event", label: "After which event?", options: []string{"pull request opened", "pull request merged", "agent finished"}, when: repeats("after an event")},
		},
		{
			{key: "limit", label: "Stop a run when it has spent", help: "In dollars.", text: newInput("0.75"), check: checkMoney},
			{key: "missed", label: "If bright was off at that time", options: []string{"run once when it is back", "skip that run"}, when: repeats("every day", "every week")},
		},
	}
}

func newStepForm() proto.Component {
	return newComponent(proto.KindForm, "New schedule",
		"A few questions per step, in the style of huh. Fields are checked when you leave them, and answers change what is asked.",
		&stepForm{steps: []string{"What", "When", "Limits"}, fields: freshSchedule()})
}

func (f *stepForm) answer(key string) string {
	for _, step := range f.fields {
		for _, q := range step {
			if q.key != key {
				continue
			}
			if q.options != nil {
				return q.options[q.pick]
			}
			return strings.TrimSpace(q.text.value())
		}
	}
	return ""
}

// shown returns the indexes of the questions that apply on a step.
func (f *stepForm) shown(step int) []int {
	var out []int
	for i, q := range f.fields[step] {
		if q.when == nil || q.when(f) {
			out = append(out, i)
		}
	}
	return out
}

func (f *stepForm) field() *question {
	shown := f.shown(f.step)
	f.at = min(max(f.at, 0), len(shown)-1)
	return &f.fields[f.step][shown[f.at]]
}

func (f *stepForm) problem(q question) string {
	if q.check == nil {
		return ""
	}
	return q.check(q.text.value())
}

func (f *stepForm) hints() []proto.Hint {
	switch {
	case f.saved:
		return keys("n", "new schedule", "e", "change this one")
	case f.quitting:
		return keys("y", "discard", "n", "keep editing", "esc", "discard and leave")
	}
	out := keys("enter", "next")
	if f.field().options != nil {
		out = append(out, keys("up/down", "choose")...)
	} else {
		out = append(out, keys("type", "answer")...)
	}
	out = append(out, keys("backtab", "previous")...)
	if f.step > 0 {
		return append(out, keys("esc", "step back")...)
	}
	if f.dirty {
		return append(out, keys("esc", "discard")...)
	}
	return out
}

func (f *stepForm) handle(k keymap.Key) bool {
	if f.saved {
		switch k.Name {
		case "n":
			*f = stepForm{steps: f.steps, fields: freshSchedule()}
		case "e", "esc":
			f.saved = false
		default:
			return false
		}
		return true
	}
	if f.quitting {
		switch k.Name {
		case "y":
			*f = stepForm{steps: f.steps, fields: freshSchedule()}
		case "n", "enter":
			f.quitting = false
		case "esc":
			// A second esc is the answer: leave without the changes.
			*f = stepForm{steps: f.steps, fields: freshSchedule()}
			return false
		}
		return true
	}
	q := f.field()
	switch k.Name {
	case "esc":
		switch {
		case f.step > 0:
			f.step, f.at = f.step-1, 0
		case f.dirty:
			f.quitting = true
		default:
			return false
		}
		return true
	case "enter", "tab":
		f.forward(q)
		return true
	case "backtab":
		q.touched = q.touched || q.options == nil && !q.text.empty()
		if f.at > 0 {
			f.at--
		} else if f.step > 0 {
			f.step--
			f.at = len(f.shown(f.step)) - 1
		}
		return true
	}
	if q.options != nil {
		return f.choose(q, k)
	}
	if k.Name == "up" || k.Name == "down" {
		return false
	}
	before := q.text.value()
	used := q.text.handle(k)
	f.dirty = f.dirty || q.text.value() != before
	return used
}

func (f *stepForm) choose(q *question, k keymap.Key) bool {
	switch k.Name {
	case "up", "k":
		q.pick = max(q.pick-1, 0)
	case "down", "j":
		q.pick = min(q.pick+1, len(q.options)-1)
	default:
		if n := int(k.Rune - '1'); n >= 0 && n < len(q.options) {
			q.pick = n
			break
		}
		return false
	}
	f.dirty = true
	return true
}

// forward leaves the field if it is valid, and the step when it was the last one.
func (f *stepForm) forward(q *question) {
	q.touched = true
	if f.problem(*q) != "" {
		return
	}
	if f.at < len(f.shown(f.step))-1 {
		f.at++
		return
	}
	for i, j := range f.shown(f.step) {
		if f.problem(f.fields[f.step][j]) != "" {
			f.fields[f.step][j].touched = true
			f.at = i
			return
		}
	}
	if f.step == len(f.steps)-1 {
		f.saved = true
		return
	}
	f.step, f.at = f.step+1, 0
}

func (f *stepForm) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 14, p) {
		return
	}
	w := min(c.w()-4, 64)
	in := c.sub(max((c.w()-w)/2, 2), min(max((c.h()-26)/2, 1), 5), w, c.h())
	if c.w() < 90 {
		in = c.sub(2, 1, w, c.h()-1)
	}
	if f.saved {
		f.drawReceipt(in, p)
		footer(c, c.h()-1, f.hints(), p)
		return
	}
	x := 0
	for i, s := range f.steps {
		mark, fg, attr := fmt.Sprint(i+1), p.Muted, boldIf(false)
		if i < f.step {
			mark, fg = "✓", p.Emerald
		} else if i == f.step {
			fg, attr = p.Text, bold
		}
		name := span{s, p.Muted, attr}
		if i == f.step {
			name.fg = p.Text
		}
		x = in.spans(x, 0, 20, span{mark + " ", fg, attr}, name)
		if i < len(f.steps)-1 {
			in.hline(x+1, 0, 4, '─', p.Border)
			x += 6
		}
	}
	y := 3
	for n, i := range f.shown(f.step) {
		y += f.drawField(in.sub(0, y, in.w(), in.h()-y-1), f.fields[f.step][i], n == f.at, p) + 1
	}
	if f.quitting {
		box := modal(c, 50, 7, "Discard this schedule?", p.Amber, p)
		box.text(0, 0, "Your answers are not saved.", p.TextDim)
		box.spans(0, 2, box.w(), bo("y", p.Accent), tx(" discard    ", p.TextDim), bo("n", p.Accent), tx(" keep editing (Enter)", p.TextDim))
	}
	footer(c, c.h()-1, f.hints(), p)
}

// drawField shows a question and returns its height. Answered choices fold to one line.
func (f *stepForm) drawField(c canvas, q question, here bool, p render.Palette) int {
	fg := p.TextDim
	if here {
		fg = p.Text
	}
	c.put(2, 0, c.w()-2, q.label, fg, boldIf(here))
	h := 2
	if q.options != nil {
		if !here {
			c.text(2, 1, q.options[q.pick], p.Accent)
			return h
		}
		for i, o := range q.options {
			mark, ofg := "◦ ", p.TextDim
			if i == q.pick {
				c.wash(2, 1+i, c.w()-2, 1, p.FocusBg)
				mark, ofg = "◉ ", p.Text
			}
			c.spans(3, 1+i, c.w()-3, tx(mark, ofg), tx(o, ofg))
		}
		h = 1 + len(q.options)
	} else {
		if here {
			c.wash(2, 1, c.w()-2, 1, p.SurfaceHi)
			q.text.draw(c, 3, 1, c.w()-5, q.help, p)
		} else if q.text.value() == "" {
			c.text(2, 1, "not answered", p.Muted)
		} else {
			c.put(2, 1, c.w()-2, q.text.value(), p.Accent, 0)
		}
		if msg := f.problem(q); q.touched && msg != "" {
			c.spans(2, 2, c.w()-2, tx("✗ "+msg, p.Rose))
			h = 3
		} else if here && q.text.value() != "" {
			c.put(2, 2, c.w()-2, q.help, p.Muted, 0)
			h = 3
		}
	}
	if here {
		c.vline(0, 0, h, '┃', p.Focus)
	}
	return h
}

func (f *stepForm) drawReceipt(c canvas, p render.Palette) {
	when := f.answer("repeat")
	switch when {
	case "every day":
		when += " at " + f.answer("time")
	case "every week":
		when = "every " + f.answer("day") + " at " + f.answer("time")
	default:
		when = "after " + f.answer("event")
	}
	c.spans(0, 0, c.w(), bo("✓ ", p.Emerald), bo(f.answer("name"), p.Text), tx(" is scheduled", p.Text))
	for i, row := range [][2]string{{"Runs", f.answer("pipeline")}, {"When", when}, {"Limit", "$" + strings.TrimPrefix(f.answer("limit"), "$") + " a run"}} {
		c.text(2, 2+i, row[0], p.Muted)
		c.put(12, 2+i, c.w()-12, row[1], p.TextDim, 0)
	}
	if f.answer("repeat") != "after an event" {
		c.text(2, 5, "Missed", p.Muted)
		c.put(12, 5, c.w()-12, f.answer("missed"), p.TextDim, 0)
	}
}
