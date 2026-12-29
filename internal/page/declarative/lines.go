package declarative

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

// Line is one row of a page. Its Key tells it from the others and stays the same after an update.
type Line struct {
	Key     string
	Section string
	Heading bool // its section has a heading
	Height  int  // lines that it takes; 0 is one
	Under   int  // the number of the line that it belongs to, counted from 1; 0 is none
	Pinned  bool // it shows although that line is closed
	// These are for a Spec with Tall: empty lines that it wants above and below it, its height while the cursor
	// is on it, and the line of a caret in it.
	Above, Below int
	Active       func() int
	Caret        *int
	Record       domain.Record
	Values       func() []value.Field // asked only while it is in sight
}

// lines is the Dataset of a page.
type lines struct {
	all []Line
	at  map[string]int
}

func linesOf(all []Line) lines {
	l := lines{all: all, at: make(map[string]int, len(all))}
	for i := len(all) - 1; i >= 0; i-- { // the first one counts when two have the same key
		l.at[all[i].Key] = i
	}
	return l
}

func (l lines) loaded() value.Loaded[presenter.Dataset] {
	return value.Loaded[presenter.Dataset]{Value: l, State: value.Ready}
}

func (l lines) index(key string) (int, bool) { i, ok := l.at[key]; return i, ok }
func (l lines) has(key string) bool          { _, ok := l.at[key]; return ok }

func (l lines) record(i int) (domain.Record, bool) {
	if i < 0 || i >= len(l.all) {
		return domain.Record{}, false
	}
	rec := l.all[i].Record
	return rec, !rec.Ref().IsZero()
}

func refOf(key string) value.Ref { return value.Ref{ID: key} }

func (l lines) Len() int                 { return len(l.all) }
func (l lines) Ref(i int) value.Ref      { return refOf(l.all[i].Key) }
func (l lines) Parent(i int) (int, bool) { return l.all[i].Under - 1, l.all[i].Under > 0 }

func (l lines) Value(i int, property string) value.FieldValue {
	switch line := &l.all[i]; property {
	case "section":
		return value.TextOf(line.Section)
	case "heading":
		return value.BoolOf(line.Heading)
	case "lines":
		return value.IntOf(max(1, line.Height))
	case "pinned":
		return value.BoolOf(line.Pinned)
	case "above":
		return value.IntOf(line.Above)
	case "below":
		return value.IntOf(line.Below)
	case "active":
		if line.Active != nil {
			return value.IntOf(line.Active())
		}
		return value.IntOf(line.Height)
	case "caret":
		if line.Caret == nil {
			return value.FieldValue{}
		}
		return value.IntOf(*line.Caret)
	}
	return value.Find(l.fields(i), property)
}

func (l lines) fields(i int) []value.Field {
	if l.all[i].Values == nil {
		return nil
	}
	return l.all[i].Values()
}

func (l lines) Item(i int) presenter.ItemPresenter { return &item{of: l, at: i} }

// ofLine are the values that each line has.
var ofLine = []string{"section", "heading", "lines"}

// item is a line in sight. It asks for its values when a view needs the first of them, and only once.
type item struct {
	of   lines
	at   int
	made presenter.ItemPresenter
}

func (x *item) get() presenter.ItemPresenter {
	if x.made == nil {
		x.made = presenter.NewItem(value.Record{Ref: x.Ref(), Fields: x.of.fields(x.at)}, value.NounDef{}, nil, nil)
	}
	return x.made
}

func (x *item) Ref() value.Ref { return x.of.Ref(x.at) }
func (x *item) Title() string  { return x.get().Title() }
func (x *item) Prop(name string) (presenter.PropertyView, bool) {
	if slices.Contains(ofLine, name) {
		v := x.of.Value(x.at, name)
		return presenter.PropertyView{Value: v, Display: v.String()}, true
	}
	return x.get().Prop(name)
}

func (x *item) AllProperties() []presenter.PropertyView {
	var out []presenter.PropertyView
	for _, name := range ofLine {
		v, _ := x.Prop(name)
		out = append(out, v)
	}
	return append(out, x.get().AllProperties()...)
}

func (x *item) Badges() []presenter.Badge      { return x.get().Badges() }
func (x *item) Facts() value.Facts             { return nil }
func (x *item) Capabilities() []value.ActionID { return nil }

// Text, Toned and Flag are the values that pages use most.
func Text(name, text string) value.Field { return value.Field{Name: name, Value: value.TextOf(text)} }
func Flag(name string, on bool) value.Field {
	return value.Field{Name: name, Value: value.BoolOf(on)}
}

func Toned(name, text, tone string) value.Field {
	return value.Field{Name: name, Value: value.Toned(text, tone)}
}

// Word is a piece of a text that has several colors.
type Word struct {
	Text, Tone, Weight string
	Bold, Cut          bool // one that is cut has no "…"
}

func Words(name string, all ...Word) value.Field {
	out := make([]value.FieldValue, len(all))
	for i, w := range all {
		if w.Bold {
			w.Weight = "bold"
		}
		out[i] = value.ObjectOf(Text("text", w.Text), Text("tone", w.Tone), Text("weight", w.Weight), Flag("cut", w.Cut))
	}
	return value.Field{Name: name, Value: value.ListOf(out...)}
}
