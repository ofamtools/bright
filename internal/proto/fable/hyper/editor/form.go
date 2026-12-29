// Package editor is the form of the Hyperskills set: a sidebar of sections, an
// editor for the fields and a result panel that keeps score while you edit.
package editor

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/look"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/settings"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	panelSections = iota
	panelFields
	panelResult
)

// change is one edit that u can take back.
type change struct {
	field int
	old   string
}

// finding is one row of the result panel: a change or a problem of a field.
type finding struct {
	field   int
	problem string
}

type form struct {
	fields  []*settings.Field
	panel   int
	section int
	at      [4]int // the field row of every section: kept while you are elsewhere
	result  kit.Cursor
	editing bool
	edit    kit.Input
	before  string
	undo    []change
	asking  bool // the question before the delete
	typed   kit.Input
	deleted bool
	said    string
}

// New returns the pipeline settings form.
func New() proto.Component {
	f := &form{fields: settings.Pipeline(), panel: panelFields, edit: kit.NewInput(""), typed: kit.NewInput("")}
	return look.New(proto.KindForm, "Pipeline settings",
		"Sections, fields and a result panel: every change is live and u takes it back, a wrong value never reaches the pipeline.",
		38, 11, f)
}

func (f *form) get(id string) string {
	for _, fl := range f.fields {
		if fl.ID() == id {
			return fl.Value()
		}
	}
	return ""
}

// inSection lists the fields of the open section.
func (f *form) inSection() []int {
	var out []int
	for i, fl := range f.fields {
		if fl.Section() == f.section {
			out = append(out, i)
		}
	}
	return out
}

func (f *form) focused() int {
	in := f.inSection()
	return in[kit.Clamp(f.at[f.section], 0, len(in)-1)]
}

// findings is the result: first what changed, then what is wrong.
func (f *form) findings() (changes, problems []finding) {
	for i, fl := range f.fields {
		if fl.Changed() {
			changes = append(changes, finding{field: i})
		}
		if p := fl.Problem(f.get); p != "" {
			problems = append(problems, finding{i, p})
		}
	}
	return
}

// settle runs after every change: a value that passes becomes what the pipeline uses.
func (f *form) settle() {
	for _, fl := range f.fields {
		if fl.Problem(f.get) == "" {
			fl.Keep()
		}
	}
}

func (f *form) apply(i int, v string) {
	fl := f.fields[i]
	if fl.Value() == v {
		return
	}
	f.undo = append(f.undo, change{i, fl.Value()})
	fl.Set(v)
	f.settle()
	f.said = fl.Label() + " is now " + v
}

// named reports whether the typed text is the full name of the pipeline.
func (f *form) named() bool { return f.typed.Text() == f.target() }

func (f *form) Typing() bool { return f.editing || f.asking }

func (f *form) Hints() []proto.Hint {
	switch {
	case f.deleted:
		return kit.Hints("r", "bring the sample back")
	case f.asking:
		if f.named() {
			return kit.Hints("enter", "delete for good", "esc", "keep the pipeline")
		}
		return kit.Hints("type", "the name", "esc", "keep the pipeline")
	case f.editing:
		return kit.Hints("type", "text", "enter", "keep it", "esc", "restore the old text", "tab", "keep it and go on")
	}
	var h []proto.Hint
	switch f.panel {
	case panelSections:
		h = kit.Hints("j/k", "section", "enter", "to its fields")
	case panelResult:
		h = kit.Hints("j/k", "row", "enter", "go to the field")
	default:
		switch f.fields[f.focused()].Kind() {
		case settings.Text:
			h = kit.Hints("enter", "edit the text")
		case settings.Toggle:
			h = kit.Hints("space", "switch")
		case settings.Action:
			h = kit.Hints("enter", "delete, after a question")
		default:
			h = kit.Hints("left/right", "change")
		}
		h = append(h, kit.Hints("j/k", "field")...)
	}
	h = append(h, kit.Hints("tab", "next panel", "[/]", "section")...)
	if n := len(f.undo); n > 0 {
		h = append(h, kit.Hints("u", "undo "+f.fields[f.undo[n-1].field].Label())...)
	}
	return h
}

func (f *form) Handle(k keymap.Key) bool {
	switch {
	case f.deleted:
		if k.Name == "r" {
			*f = form{fields: settings.Pipeline(), panel: panelFields, edit: f.edit, typed: f.typed, said: "the sample is back"}
			return true
		}
		return false
	case f.asking:
		f.handleAsking(k)
		return true
	case f.editing:
		f.handleEditing(k)
		return true
	}
	switch k.Name {
	case "tab":
		f.panel = (f.panel + 1) % 3
	case "backtab":
		f.panel = (f.panel + 2) % 3
	case "[":
		f.section = (f.section + len(settings.Sections()) - 1) % len(settings.Sections())
	case "]":
		f.section = (f.section + 1) % len(settings.Sections())
	case "u":
		if n := len(f.undo); n > 0 {
			last := f.undo[n-1]
			f.undo = f.undo[:n-1]
			f.fields[last.field].Set(last.old)
			f.settle()
			f.said = "taken back: " + f.fields[last.field].Label() + " is " + last.old + " again"
		}
	default:
		switch f.panel {
		case panelSections:
			return f.handleSections(k)
		case panelResult:
			return f.handleResult(k)
		}
		return f.handleFields(k)
	}
	return true
}

func (f *form) handleSections(k keymap.Key) bool {
	var cur kit.Cursor
	cur.Set(f.section)
	switch {
	case k.Name == "enter" || k.Name == "right" || k.Name == "l":
		f.panel = panelFields
	case cur.Key(k, len(settings.Sections())):
		f.section = cur.At(len(settings.Sections()))
	default:
		return false
	}
	return true
}

func (f *form) handleResult(k keymap.Key) bool {
	changes, problems := f.findings()
	all := append(changes, problems...)
	if k.Name == "enter" {
		if len(all) > 0 {
			f.jump(all[f.result.At(len(all))].field)
		}
		return true
	}
	return f.result.Key(k, len(all))
}

// jump puts the keys on one field, wherever they were.
func (f *form) jump(i int) {
	f.section, f.panel = f.fields[i].Section(), panelFields
	for row, have := range f.inSection() {
		if have == i {
			f.at[f.section] = row
		}
	}
}

func (f *form) handleFields(k keymap.Key) bool {
	i := f.focused()
	fl := f.fields[i]
	var cur kit.Cursor
	cur.Set(f.at[f.section])
	switch {
	case cur.Key(k, len(f.inSection())):
		f.at[f.section] = cur.At(len(f.inSection()))
	case k.Name == "enter" && fl.Kind() == settings.Text:
		f.editing, f.before = true, fl.Value()
		f.edit.Set(fl.Value())
	case k.Name == "enter" && fl.Kind() == settings.Action:
		f.asking = true
		f.typed.Clear()
	case (k.Name == "space" || k.Name == "enter") && fl.Kind() == settings.Toggle:
		f.apply(i, fl.Next(1))
	case k.Name == "left" || k.Name == "h" || k.Name == "-":
		f.apply(i, fl.Next(-1))
	case k.Name == "right" || k.Name == "l" || k.Name == "+" || k.Name == "space":
		f.apply(i, fl.Next(1))
	default:
		return false
	}
	return true
}

// handleEditing gives every key to the text. The text is live while you type;
// esc puts back what was there before.
func (f *form) handleEditing(k keymap.Key) {
	i := f.focused()
	fl := f.fields[i]
	switch k.Name {
	case "esc":
		fl.Set(f.before)
		f.editing = false
	case "enter", "tab":
		f.editing = false
		if fl.Value() != f.before {
			f.undo = append(f.undo, change{i, f.before})
			f.said = fl.Label() + " is now " + shown(fl.Value())
		}
		if k.Name == "tab" {
			f.panel = panelResult
		}
	default:
		f.edit.Key(k)
		fl.Set(f.edit.Text())
		return // half-typed text is shown and checked, and settles when the edit ends
	}
	f.settle()
}

func (f *form) handleAsking(k keymap.Key) {
	switch k.Name {
	case "esc":
		f.asking, f.said = false, "nothing was deleted"
	case "enter":
		// A pasted line break lands here too: without the full name it does nothing.
		if f.named() {
			f.asking, f.deleted = false, true
		}
	default:
		f.typed.Key(k)
	}
}

// target is the name the pipeline runs under: the last name that passed.
func (f *form) target() string { return f.fields[0].Good() }

func (f *form) Tick(time.Time) bool { return false }
