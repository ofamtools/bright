// Package formrules runs the nested picker/draft flow for editing contextual field rules.
package formrules

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/form/ruleform"
	"ofam.dev/mabuchii/internal/page/picker"
)

// RuleField attaches the target noun ID to a rule-typed field and reports whether it holds rules.
func RuleField(rec domain.Record, field form.Field, get func(context.Context, domain.Ref) (domain.Record, error)) (form.Field, bool) {
	if rec.Kind == "" {
		return field, false
	}
	noun, _ := get(context.Background(), domain.Ref{Kind: "noun", ID: rec.Kind})
	spec, _ := noun.NounSchema().PropertySpec(field.Name)
	isRules := spec.Type == ruleform.Type
	if rec.Kind == "noun" && (isRules || field.Name == "properties") {
		field.Of = rec.ID
	} else if isRules {
		field.Of = rec.Kind
	}
	return field, isRules
}

// Host supplies the modal dialog callbacks needed to edit field-visibility rules.
type Host struct {
	Pick   func(title, hint string, items []picker.Item, onPick func(picker.Item))
	Draft  func(title string, fields []form.Field, onSubmit func(map[string]any))
	HasErr func() bool
}

// Edit opens the recursive rule-editor picker loop and forwards each update to put.
func Edit(h Host, rules *ruleform.Editor, put func([]any)) {
	changed := func() {
		put(rules.Value())
		if !h.HasErr() {
			Edit(h, rules, put)
		}
	}
	condition := func(group int, name string) {
		h.Draft("Shown when", rules.Fields(group, name), func(values map[string]any) {
			rules.Set(group, name, values)
			changed()
		})
	}
	h.Pick(rules.Title()+" · shown when", "All conditions of one group have to fit", rules.Items(), func(it picker.Item) {
		switch what, group, name := ruleform.Row(it.ID); what {
		case ruleform.Edit:
			condition(group, name)
		case ruleform.Add:
			h.Pick("Property", "Which property to compare", rules.Properties(), func(prop picker.Item) { condition(group, prop.ID) })
		case ruleform.Remove:
			h.Pick("Remove a condition", "It goes at once", rules.Conditions(), func(cond picker.Item) {
				_, group, name := ruleform.Row(cond.ID)
				rules.Drop(group, name)
				changed()
			})
		}
	})
}
