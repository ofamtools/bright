package app

import (
	"bright/internal/app/formrules"
	"bright/internal/page/form"
	"bright/internal/page/form/ruleform"
)

func (a *App) ruleField(field form.Field) (form.Field, bool) {
	fp, ok := a.over.activeFormPage()
	if !ok {
		return field, false
	}
	return formrules.RuleField(fp.Record(), field, a.store.Get)
}

func (a *App) editRules(rules *ruleform.Editor, put func([]any)) {
	formrules.Edit(formrules.Host{
		Pick: a.openNestedPicker,
		Draft: func(title string, fields []form.Field, onSubmit func(map[string]any)) {
			a.beginDraft(title, fields, nil, nil, onSubmit)
		},
		HasErr: func() bool { _, isErr := a.ui.status(); return isErr },
	}, rules, put)
}
