package form

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/form/fieldrule"
	"ofam.dev/mabuchii/internal/render"
)

// ContextualSetting turns on that a form shows a field only when its rules fit the other values.
const ContextualSetting = "ui.contextual_form_fields"

// FieldOf is the field for a property with its value.
func FieldOf(ps domain.PropertySpec, value any) Field {
	return Field{
		Name: ps.Name, Label: cmp.Or(ps.Label, ps.Name), Type: EffectiveFieldType(ps, value), Options: ps.Options,
		TargetKind: ps.TargetKind, ListOf: ps.ListOf, Value: value, FieldVisibility: ps.FieldVisibility,
	}
}

// readRules checks the rules of all fields against the present values, and tells if other fields
// are in sight now.
func (p *Page) readRules(s page.Snapshot) bool {
	hasRules := func(f Field) bool { return len(f.FieldVisibility) > 0 }
	if p.flip || !slices.ContainsFunc(p.fields, hasRules) || s != nil && !s.Flag(ContextualSetting, true) {
		return p.shown.Read(make([]bool, len(p.fields)))
	}
	values := map[string]any{}
	maps.Copy(values, p.rec.Props)
	for _, f := range p.fields {
		values[f.Name] = f.Value
	}
	out := make([]bool, len(p.fields))
	for i, f := range p.fields {
		out[i] = !fieldrule.Visible(f.FieldVisibility, values)
	}
	return p.shown.Read(out)
}

// goTo puts the focus on a field, also on one that its rules leave out.
func (p *Page) goTo(idx int) {
	p.fieldIdx = idx
	p.shown.Reveal(idx)
}

const (
	defaultAllFieldsKey = "alt+a"
	defaultLayoutKey    = "alt+v"
	defaultSubmitKey    = "ctrl+s"
	defaultReadlineHome = "ctrl+a"
)

// contextLine says how many fields the rules leave out and how to change that, or "".
func (p *Page) contextLine() string {
	n := p.shown.Contextual()
	switch {
	case n == 0:
		return ""
	case p.shown.All():
		return fmt.Sprintf(" all fields, %d contextual · %s hide ", n, defaultAllFieldsKey)
	}
	return fmt.Sprintf(" %d contextual hidden · %s all ", n, defaultAllFieldsKey)
}

// labelText is the label of a field, marked when it is only in sight because all fields are. It is
// never wider than w. The mark is cut first where it would leave too little of the label.
func (p *Page) labelText(row seen, w int) string {
	var mark string
	if p.shown.ByRule(row.idx) {
		mark = " (contextual)"
	} else if row.fld.Preset {
		mark = " (pre-set)"
	}
	if mark == "" {
		return fit(row.fld.Label, w)
	}
	if room := w - len(mark); room >= min(8, render.StringWidth(row.fld.Label)) {
		return fit(row.fld.Label, room) + mark
	}
	return fit(row.fld.Label+mark, w)
}

func clickable(at declarative.Place, kind, id string, idx int) {
	clickableRect(at, at.Rect, kind, id, idx)
}

func clickableRect(at declarative.Place, rect render.Rect, kind, id string, idx int) {
	at.Canvas.Screen.AddHit(render.HitZone{Rect: rect, Scope: "modal", Kind: kind, ID: id, Index: idx})
}
