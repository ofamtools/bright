package catalog

// checklistActions declares catalog actions for the Checklists page.
// The default jump keybinding (`g O`) lives in bindings.go (`bind.page.checklists`)
// via `ui.page.goto` so appending checklistActions() in BuiltinActions() never clashes.
func checklistActions() []ActionSpec {
	return []ActionSpec{
		{
			ID:          "ui.page.checklists",
			Surface:     WindowOnly,
			Noun:        "ui",
			Verb:        "checklists_page",
			Title:       "Open Checklists page",
			ShortLabel:  "checklists",
			Description: "Open custom named checklists with per-list custom states and inline outliner editing.",
			Tier:        "atomic",
			Mode:        "normal",
		},
		{
			ID:          "checklist_item.fold",
			Surface:     WindowOnly,
			Noun:        "checklist_item",
			Verb:        "fold",
			Single:      true,
			Title:       "Fold or unfold checklist subtree",
			Description: "Collapse or expand a checklist item's nested subtree (toggle, collapse, expand, collapse_all, expand_all).",
			Tier:        "atomic",
			Mode:        "minor.checklist_item",
			ShortLabel:  "fold/unfold",
			When:        "focusedKind==checklist_item",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "checklist_item"},
				{Name: "state", Type: "string", Enum: []string{"toggle", "collapse", "expand", "collapse_all", "expand_all"}, Default: "toggle"},
			},
		},
	}
}
