package presenter

import (
	"slices"

	"bright/internal/tui/value"
)

type form struct {
	ref    value.Ref
	specs  []value.Property
	values []value.Field
	labels map[value.Ref]string
	state  value.RegionState
}

// NewForm presents the properties of a record with what State.Draft has for them.
func NewForm(ref value.Ref, specs []value.Property, values []value.Field, labels map[value.Ref]string, st value.RegionState) FormPresenter {
	return form{ref: ref, specs: specs, values: values, labels: labels, state: st.Clone()}
}

func (f form) at(p value.Property) FormField {
	v := value.Find(f.values, p.Name)
	draft := value.Find(f.state.Draft, p.Name)
	touched := draft.Kind() != value.Absent
	if touched {
		v = draft
	} else if v.Kind() == value.Absent {
		v = p.Default
	}
	out := FormField{View: present(p, v, f.labels), Touched: touched, Focused: f.state.Cursor == value.NodeID(p.Name)}
	if text, ok := v.Text(); p.Required && (v.Missing() || ok && text == "") {
		out.Problem = "needs a value"
	}
	return out
}

func (f form) Field(name string) (FormField, bool) {
	i := slices.IndexFunc(f.specs, func(p value.Property) bool { return p.Name == name })
	if i < 0 {
		return FormField{}, false
	}
	return f.at(f.specs[i]), true
}

func (f form) Fields() []FormField {
	out := make([]FormField, len(f.specs))
	for i, p := range f.specs {
		out[i] = f.at(p)
	}
	return out
}

func (f form) Focused() (FormField, bool) { return f.Field(string(f.state.Cursor)) }
func (f form) Changes() []value.Field     { return slices.Clone(f.state.Draft) }

func (f form) Missing() []value.Property {
	var out []value.Property
	for _, x := range f.Fields() {
		if x.Problem != "" {
			out = append(out, x.View.Spec)
		}
	}
	return out
}

func (f form) Facts() value.Facts {
	missing := len(f.Missing()) > 0
	return value.Facts{flag("dirty", len(f.state.Draft) > 0), flag("complete", !missing), flag("invalid", missing)}
}

func (f form) Capabilities() []value.ActionID {
	if len(f.state.Draft) == 0 || len(f.Missing()) > 0 {
		return nil
	}
	return []value.ActionID{"form.submit"}
}

func (f form) State() value.RegionState { return f.state.Clone() }

func (f form) Transition(m value.UIMotion) (FormPresenter, []value.Op, []value.Effect) {
	f.state = f.State()
	switch m.Kind {
	case value.MotionMove:
		at := slices.IndexFunc(f.specs, func(p value.Property) bool { return value.NodeID(p.Name) == f.state.Cursor })
		if len(f.specs) > 0 {
			f.state.Cursor = value.NodeID(f.specs[max(0, min(at+m.By, len(f.specs)-1))].Name)
		}
	case value.MotionTo:
		if _, ok := f.Field(m.Name); ok {
			f.state.Cursor = value.NodeID(m.Name)
		}
	case value.MotionSet:
		f.state.Draft = slices.DeleteFunc(f.state.Draft, func(x value.Field) bool { return x.Name == m.Name })
		f.state.Draft = append(f.state.Draft, value.Field{Name: m.Name, Value: m.Value})
	case value.MotionSubmit:
		if len(f.Capabilities()) > 0 {
			return f, []value.Op{value.OpPatch{Ref: f.ref, Set: f.Changes()}}, nil
		}
	}
	return f, nil, nil
}
