package presenter

import (
	"cmp"
	"slices"

	"bright/internal/tui/value"
)

type item struct {
	rec    value.Record
	noun   value.NounDef
	labels map[value.Ref]string
	can    []value.ActionID
}

// NewItem presents one record. A field that the noun does not describe is presented too, by its name. labels
// are the titles of the records that it links to; one that is not there yet reads "loading".
func NewItem(rec value.Record, noun value.NounDef, labels map[value.Ref]string, can []value.ActionID) ItemPresenter {
	return item{rec: rec, noun: noun, labels: labels, can: can}
}

func (i item) Ref() value.Ref { return i.rec.Ref }

func (i item) Title() string {
	v, _ := i.Prop("title")
	return v.Display
}

func (i item) Prop(name string) (PropertyView, bool) {
	at := slices.IndexFunc(i.noun.Properties, func(p value.Property) bool { return p.Name == name })
	if at >= 0 {
		return present(i.noun.Properties[at], value.Find(i.rec.Fields, name), i.labels), true
	}
	if v := value.Find(i.rec.Fields, name); v.Kind() != value.Absent {
		return present(value.Property{Name: name}, v, i.labels), true
	}
	return PropertyView{}, false
}

func (i item) AllProperties() []PropertyView {
	var out []PropertyView
	for _, p := range i.noun.Properties {
		out = append(out, present(p, value.Find(i.rec.Fields, p.Name), i.labels))
	}
	for _, f := range i.rec.Fields {
		if !slices.ContainsFunc(i.noun.Properties, func(p value.Property) bool { return p.Name == f.Name }) {
			out = append(out, present(value.Property{Name: f.Name}, f.Value, i.labels))
		}
	}
	return out
}

func (i item) Badges() []Badge {
	var out []Badge
	for _, v := range i.AllProperties() {
		if v.Tone != "" && v.Display != "" {
			out = append(out, Badge{v.Spec.Name, v.Display, v.Tone})
		}
	}
	return out
}

func (i item) Facts() value.Facts             { return nil }
func (i item) Capabilities() []value.ActionID { return slices.Clone(i.can) }

// present is the one place that turns a property and its value into text, tone and control.
func present(p value.Property, v value.FieldValue, labels map[value.Ref]string) PropertyView {
	out := PropertyView{Spec: p, Value: v, Display: v.String(), Control: cmp.Or(p.Type, controlOf(v.Kind()))}
	if ref, ok := v.Ref(); ok {
		out.Display = cmp.Or(labels[ref], "loading")
	}
	_, out.Tone = v.AsToned()
	if len(p.Options) == 0 {
		return out
	}
	out.Control = "picker"
	for _, o := range p.Options {
		if text, ok := v.Text(); ok && o.ID == text {
			out.Display, out.Tone = cmp.Or(o.Title, o.ID), o.Tone
		}
	}
	return out
}

func controlOf(k value.ValueKind) string {
	switch k {
	case value.Bool:
		return "toggle"
	case value.Int, value.Float:
		return "number"
	case value.Time:
		return "date"
	case value.RefTo:
		return "ref"
	}
	return "text"
}

// row adds what only the collection knows. Its own facts come first.
type row struct {
	inner   ItemPresenter
	of      *collection // never changed
	at, top int
	partial bool
}

func (r row) Ref() value.Ref                        { return r.inner.Ref() }
func (r row) Title() string                         { return r.inner.Title() }
func (r row) Prop(name string) (PropertyView, bool) { return r.inner.Prop(name) }
func (r row) AllProperties() []PropertyView         { return r.inner.AllProperties() }
func (r row) Badges() []Badge                       { return r.inner.Badges() }
func (r row) Facts() value.Facts {
	return append(r.of.facts(r.at, r.top, r.partial), r.inner.Facts()...)
}
func (r row) Capabilities() []value.ActionID { return r.inner.Capabilities() }
