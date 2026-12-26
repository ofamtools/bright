package catalog

func finderActions() []ActionSpec {
	return []ActionSpec{{
		ID: "record.show_in_finder", Noun: "record", Verb: "show_in_finder",
		Title: "Show in Finder", Description: "Open the Finder with the place of a record selected: a file, a folder, a repo, a worktree, the folder of a pane or a run. It opens a window on the owner's screen. On Linux it opens the folder.",
		Tier: "atomic", Mode: "normal", DefaultKey: "g F", ShortLabel: "show in Finder", When: "hasPlace",
		Params: []ParamSpec{
			{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Noun of the record"},
			{Name: "id", Type: "ref", TargetKindFrom: "kind", Description: "The record"},
			{Name: "path", Type: "string", Description: "A path instead of the record's own. With a record it can be relative to its folder"},
			{Name: "property", Type: "string", Description: "Which property holds the path, when the record has several, such as artifactsDir of a run"},
		},
	}}
}
