package catalog

// nounsActions open the Nouns page and manage missing actions and auto-tailor entries.
// None take a keybinding so existing bindings stay untouched.
func nounsActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.page.nouns", Surface: WindowOnly, Noun: "ui", Verb: "page_nouns", Tier: "atomic", Mode: "normal",
			Title: "Open Nouns", ShortLabel: "nouns",
			Description: "Open the Nouns page: nouns on the left, and look, opens-on home, pages, actions, bindings, minor mode, and missing actions on the right.",
		},
		{
			ID: "noun.missing_action", Noun: "noun", Verb: "missing_action", Tier: "mid", Mode: "normal",
			Title: "Add missing action for noun", ShortLabel: "missing action",
			Description: "Write down an action you wish a noun had. Creates a task under that noun's Tailor task, even when the noun is already marked done.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "Noun kind this wished-for action belongs to"},
				{Name: "title", Type: "string", Required: true, Description: "Short description of the action you wish the noun had"},
				{Name: "details", Type: "string", Description: "Optional notes, context, or desired behavior"},
			},
		},
		{
			ID: "noun.sync_tailors", Noun: "noun", Verb: "sync_tailors", Tier: "mid", Mode: "normal",
			Title: "Sync tailor tasks and lanes for every noun", ShortLabel: "sync tailors",
			Description: "Ensure every noun has its own task and lane under Tailor every noun.",
			Params: []ParamSpec{
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project ID for the Tailor every noun root task"},
			},
		},
	}
}
