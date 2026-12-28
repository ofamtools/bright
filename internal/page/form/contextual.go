package form

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/form/fieldrule"
	"bright/internal/render"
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

// contextLine says how many fields the rules leave out and how to change that, or "".
func (p *Page) contextLine() string {
	n := p.shown.Contextual()
	switch {
	case n == 0:
		return ""
	case p.shown.All():
		return fmt.Sprintf(" all fields, %d contextual · alt+a hide ", n)
	}
	return fmt.Sprintf(" %d contextual hidden · alt+a all ", n)
}

// labelText is the label of a field, marked when it is only in sight because all fields are. It is
// never wider than w. The mark is cut first where it would leave too little of the label.
func (p *Page) labelText(row seen, w int) string {
	const mark, enough = " (contextual)", 8
	label, room := row.fld.Label, w-len(mark)
	switch {
	case !p.shown.ByRule(row.idx):
		return fit(label, w)
	case room < min(enough, render.StringWidth(label)):
		return fit(label+mark, w)
	}
	return fit(label, room) + mark
}

func clickable(at declarative.Place, kind, id string, idx int) {
	at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "modal", Kind: kind, ID: id, Index: idx})
}
