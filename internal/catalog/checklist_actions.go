package catalog

// checklistActions declares catalog actions for the Checklists page.
// The default jump keybinding (`g O`) lives in bindings.go (`bind.page.checklists`)
// via `ui.page.goto` so appending checklistActions() in BuiltinActions() never clashes.
func checklistActions() []ActionSpec {
	return []ActionSpec{
		{
			ID:          "ui.page.checklists",
			Noun:        "ui",
			Verb:        "checklists_page",
			Title:       "Open Checklists page",
			ShortLabel:  "checklists",
			Description: "Open custom named checklists with per-list custom states and inline outliner editing.",
			Tier:        "atomic",
			Mode:        "normal",
		},
	}
}
