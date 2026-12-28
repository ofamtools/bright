package app

import (
	"context"

	"bright/internal/domain"
	"bright/internal/page/form"
	"bright/internal/page/form/ruleform"
	"bright/internal/page/picker"
)

// ruleField adds to a field the noun whose properties it describes, and tells if its value are
// the rules themselves.
func (a *App) ruleField(field form.Field) (form.Field, bool) {
	fp, ok := a.over.activeFormPage()
	if !ok || fp.Record().Kind == "" {
		return field, false
	}
	rec := fp.Record()
	noun, _ := a.store.Get(context.Background(), domain.Ref{Kind: "noun", ID: rec.Kind})
	spec, _ := noun.NounSchema().PropertySpec(field.Name) // the resolved type would be json
	isRules := spec.Type == ruleform.Type
	if rec.Kind == "noun" && (isRules || field.Name == "properties") {
		field.Of = rec.ID
	} else if isRules {
		field.Of = rec.Kind
	}
	return field, isRules
}

// editRules lists the conditions under which a field is shown. put gets the rules after every
// change, and then the list is back.
func (a *App) editRules(rules *ruleform.Editor, put func([]any)) {
	changed := func() {
		put(rules.Value())
		if _, isErr := a.ui.status(); !isErr {
			a.editRules(rules, put)
		}
	}
	condition := func(group int, name string) {
		a.beginDraft("Shown when", rules.Fields(group, name), nil, nil, func(values map[string]any) {
			rules.Set(group, name, values)
			changed()
		})
	}
	a.openNestedPicker(rules.Title()+" · shown when", "All conditions of one group have to fit", rules.Items(), func(it picker.Item) {
		switch what, group, name := ruleform.Row(it.ID); what {
		case ruleform.Edit:
			condition(group, name)
		case ruleform.Add:
			a.openNestedPicker("Property", "Which property to compare", rules.Properties(), func(prop picker.Item) { condition(group, prop.ID) })
		case ruleform.Remove:
			a.openNestedPicker("Remove a condition", "It goes at once", rules.Conditions(), func(cond picker.Item) {
				_, group, name := ruleform.Row(cond.ID)
				rules.Drop(group, name)
				changed()
			})
		}
	})
}
