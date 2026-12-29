// Package newpipeline is the three steps that make a pipeline.
package newpipeline

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/mabuchii/internal/proto/sample"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/shell"
	"ofam.dev/o-term/vt"
)

var triggers = []string{"manual", "on push", "on tag", "schedule"}

var steps = []string{"Basics", "Stages", "Review"}

type choice struct {
	name string
	on   bool
}

type wizard struct {
	toast       *kit.Toast
	step        int
	field       int // 0 name, 1 trigger, 2 schedule
	name, when  kit.Input
	trigger     int
	stages      []choice
	cursor      kit.Cursor
	taken       []string
	errors      [3]string
	stagesError string
	created     bool
	resetting   bool
}

// New is the form.
func New() proto.Component {
	var taken []string
	for _, p := range sample.Pipelines() {
		taken = append(taken, p.Name)
	}
	toast := &kit.Toast{}
	w := &wizard{toast: toast, taken: taken}
	w.reset()
	return shell.New(proto.KindForm, "New pipeline", "Three steps with checks under each field; esc steps back and the draft stays.", toast, w)
}

func (w *wizard) reset() {
	*w = wizard{toast: w.toast, taken: w.taken, name: kit.NewInput(""), when: kit.NewInput("02:00")}
	for i, n := range []string{"plan", "implement", "gofmt + vet", "test", "review", "open PR", "babysit"} {
		w.stages = append(w.stages, choice{n, i == 1 || i == 3})
	}
}

func (w *wizard) scheduled() bool { return triggers[w.trigger] == "schedule" }

func (w *wizard) fields() int {
	if w.scheduled() {
		return 3
	}
	return 2
}

func (w *wizard) input() (kit.Input, bool) {
	if w.step != 0 || w.created || w.resetting || w.field == 1 {
		return kit.Input{}, false
	}
	if w.field == 2 {
		return w.when, true
	}
	return w.name, true
}

func (w *wizard) checkName() string {
	n := w.name.Text()
	switch {
	case n == "":
		return "a name is needed"
	case strings.ContainsFunc(n, func(r rune) bool { return r != '-' && r != '.' && (r < 'a' || r > 'z') && (r < '0' || r > '9') }):
		return "use a–z, 0–9, - and . only"
	case slices.Contains(w.taken, n):
		return "a pipeline called " + n + " already runs"
	}
	return ""
}

func (w *wizard) checkWhen() string {
	v := w.when.Text()
	if !w.scheduled() || v == "hourly" {
		return ""
	}
	if _, err := time.Parse("15:04", v); err != nil {
		return "write a time such as 02:00, or hourly"
	}
	return ""
}

func (w *wizard) chosen() []string {
	var out []string
	for _, s := range w.stages {
		if s.on {
			out = append(out, s.name)
		}
	}
	return out
}

func (w *wizard) next() {
	switch w.step {
	case 0:
		w.errors = [3]string{w.checkName(), "", w.checkWhen()}
		if bad := slices.IndexFunc(w.errors[:], func(s string) bool { return s != "" }); bad >= 0 {
			w.field = bad
			return
		}
	case 1:
		if len(w.chosen()) == 0 {
			w.stagesError = "turn at least one stage on"
			return
		}
	case 2:
		w.taken = append(w.taken, w.name.Text())
		w.created = true
		w.toast.OK("created " + w.name.Text())
		return
	}
	w.step++
}

func (w *wizard) Crumbs() []string    { return []string{"Pipelines", "New", steps[w.step]} }
func (w *wizard) Tick(time.Time) bool { return false }

func (w *wizard) Typing() bool {
	_, ok := w.input()
	return ok
}

func (w *wizard) State(p kit.Pen) (string, vt.Color) {
	switch {
	case w.created:
		return "✓ created", p.Pal().Emerald
	case w.errors != [3]string{} || w.stagesError != "":
		return "✗ fix a field", p.Pal().Rose
	}
	return "○ draft", p.Pal().TextDim
}

func (w *wizard) Context() string {
	return fmt.Sprintf("step %d of %d · %d stages on · draft is kept", w.step+1, len(steps), len(w.chosen()))
}

func (w *wizard) Keys() []proto.Hint {
	switch {
	case w.resetting:
		return kit.Hints("y", "clear the draft", "n/esc", "keep it")
	case w.created:
		return kit.Hints("enter", "start another")
	}
	var keys []proto.Hint
	switch w.step {
	case 0:
		keys = kit.Hints("tab", "next field", "enter", "continue")
		if w.field == 1 {
			keys = append(keys, proto.Hint{Key: "left/right", Label: "choose"})
		} else {
			keys = append(keys, proto.Hint{Key: "type", Label: "edit"})
		}
	case 1:
		keys = kit.Hints("j/k", "move", "space", "on/off", "J/K", "reorder", "enter", "continue", "esc", "back")
	default:
		keys = kit.Hints("enter", "create", "esc", "back")
	}
	return append(keys, proto.Hint{Key: "ctrl+r", Label: "reset"})
}

func (w *wizard) Handle(k keymap.Key) bool {
	switch {
	case w.resetting:
		switch k.Name {
		case "y":
			w.reset()
			w.toast.OK("draft cleared")
		case "n", "esc":
			w.resetting = false
		}
		return true
	case w.created:
		if k.Name != "enter" {
			return false
		}
		w.reset()
		return true
	case k.Name == "ctrl+r":
		w.resetting = true
		return true
	case k.Name == "enter":
		w.next()
		return true
	case k.Name == "esc":
		if w.step == 0 {
			return false // leaving keeps the draft
		}
		w.step--
		return true
	case w.step == 0:
		return w.basics(k)
	case w.step == 1:
		return w.pick(k)
	}
	return false
}

func (w *wizard) basics(k keymap.Key) bool {
	n := w.fields()
	switch k.Name {
	case "tab", "down":
		w.field = (w.field + 1) % n
		return true
	case "backtab", "up":
		w.field = (w.field + n - 1) % n
		return true
	}
	if w.field == 1 {
		switch k.Name {
		case "left", "h":
			w.trigger = (w.trigger + len(triggers) - 1) % len(triggers)
		case "right", "l", "space":
			w.trigger = (w.trigger + 1) % len(triggers)
		default:
			return false
		}
		w.errors[2] = ""
		return true
	}
	in, _ := w.input()
	before := in.Text()
	if !in.Key(k) {
		return false
	}
	if in.Text() != before {
		w.errors[w.field] = "" // an edited field is no longer the field that was judged
	}
	return true
}

func (w *wizard) pick(k keymap.Key) bool {
	n := len(w.stages)
	at := w.cursor.At(n)
	switch k.Name {
	case "space":
		w.stages[at].on = !w.stages[at].on
		w.stagesError = ""
	case "J", "K":
		to := at + 1
		if k.Name == "K" {
			to = at - 1
		}
		if to >= 0 && to < n {
			w.stages[at], w.stages[to] = w.stages[to], w.stages[at]
			w.cursor.Set(to)
		}
	default:
		return w.cursor.Key(k, n)
	}
	return true
}

func (w *wizard) Body(p kit.Pen) {
	c := p.Pal()
	x := 0
	for i, s := range steps {
		mark, fg := fmt.Sprintf("%d", i+1), c.Muted
		switch {
		case i < w.step || w.created:
			mark, fg = "✓", c.TextDim
		case i == w.step:
			fg = c.Text
		}
		x = p.Bold(x, 0, mark+" "+s, fg)
		if i < len(steps)-1 {
			x = p.Put(x, 0, "  ──  ", c.Border)
		}
	}
	in := p.Sub(0, 2, min(p.W(), 72), p.H()-2)
	switch {
	case w.created:
		shell.Empty(in, "✓ "+w.name.Text()+" is ready", "enter starts another · esc leaves")
	case w.step == 0:
		w.basicsBody(in)
	case w.step == 1:
		w.stagesBody(in)
	default:
		w.reviewBody(in)
	}
	if w.resetting {
		shell.Confirm(p, "Clear this draft?", []string{"name: " + cmpOr(w.name.Text(), "(empty)"), fmt.Sprintf("%d stages on", len(w.chosen()))}, "y clear   n keep")
	}
}

func cmpOr(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// label draws a field's name with the focus mark and returns where its value starts.
func (w *wizard) label(p kit.Pen, y, field int, name string) int {
	fg := p.Pal().TextDim
	if w.field == field && !w.resetting {
		p.Put(0, y, "▸", p.Focus())
		fg = p.Pal().Text
	}
	p.Bold(2, y, name, fg)
	return 12
}

func (w *wizard) text(p kit.Pen, y, field int, name, hint string, in kit.Input) {
	c := p.Pal()
	x := w.label(p, y, field, name)
	box := p.Block(x, y, min(p.W()-x, 36), 1, c.SurfaceHi)
	in.Draw(box, 1, 0, box.W()-2, w.field == field && !w.resetting, hint)
	if w.errors[field] != "" {
		p.Put(x, y+1, "✗ "+w.errors[field], c.Rose)
	}
}

func (w *wizard) basicsBody(p kit.Pen) {
	gap := 3
	if p.H() < 12 {
		gap = 2
	}
	w.text(p, 0, 0, "name", "e.g. nightly-build", w.name)
	w.choices(p, gap)
	if w.scheduled() {
		w.text(p, 2*gap, 2, "when", "02:00 or hourly", w.when)
	}
}

// choices shows every trigger side by side, or the chosen one and its place
// where they do not fit.
func (w *wizard) choices(p kit.Pen, y int) {
	c := p.Pal()
	x := w.label(p, y, 1, "trigger")
	need := 0
	for _, t := range triggers {
		need += kit.Width(t) + 4
	}
	if x+need-2 > p.W() {
		p.Put(x, y, fmt.Sprintf("‹ %s ›  %d of %d", triggers[w.trigger], w.trigger+1, len(triggers)), c.Text)
		return
	}
	for i, t := range triggers {
		mark, fg := "○ ", c.TextDim
		if i == w.trigger {
			mark, fg = "● ", c.Text
		}
		x = p.Put(x, y, mark+t, fg) + 2
	}
}

func (w *wizard) stagesBody(p kit.Pen) {
	c := p.Pal()
	if w.stagesError != "" {
		p.Put(0, 0, "✗ "+w.stagesError, c.Rose)
	} else {
		p.Put(0, 0, "they run from top to bottom", c.Muted)
	}
	list := p.Sub(0, 1, p.W(), p.H()-1)
	from, to := w.cursor.Window(len(w.stages), list.H())
	for y, s := range w.stages[from:to] {
		row := list.Sub(0, y, list.W(), 1)
		if from+y == w.cursor.At(len(w.stages)) {
			row = list.Select(y, !w.resetting)
			row.Put(0, 0, "▸", p.Focus())
		}
		box, fg := "[ ]", c.TextDim
		if s.on {
			box, fg = "[x]", c.Text
		}
		row.Put(2, 0, box, fg)
		row.Put(6, 0, s.name, fg)
	}
}

func (w *wizard) reviewBody(p kit.Pen) {
	c := p.Pal()
	when := triggers[w.trigger]
	if w.scheduled() {
		when += " " + w.when.Text()
	}
	for i, kv := range [][2]string{{"name", w.name.Text()}, {"trigger", when}} {
		p.Put(2, i, kv[0], c.Muted)
		p.Bold(12, i, kv[1], c.Text)
	}
	p.Put(2, 3, "stages", c.Muted)
	for i, s := range w.chosen() {
		p.Put(12, 3+i, fmt.Sprintf("%d  %s", i+1, s), c.Text)
	}
}
