package catalog

// fileActions change a file whole.
func fileActions() []ActionSpec {
	return notBuilt([]ActionSpec{
		{
			ID: "file.add_texts", Noun: "file", Verb: "add_texts", Tier: "atomic", Mode: "normal",
			Title: "Put texts into a file", ShortLabel: "add texts",
			Description: "Put texts at the start or the end of a file.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true},
				{Name: "texts", Type: "json", Required: true, Description: "A list of texts"},
				{Name: "at", Type: "string", Enum: []string{"start", "end"}, Default: "end"},
			},
		},
		{
			ID: "file.replace", Noun: "file", Verb: "replace", Tier: "atomic", Mode: "normal", Destructive: true,
			Title: "Put a file in place of another", ShortLabel: "replace file",
			Description: "Put a file in place of another in one move, and keep the old one.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true},
				{Name: "with", Type: "string", Required: true, Description: "The new file"},
				{Name: "keep", Type: "string", Description: "Where the old one goes (default: beside it)"},
			},
		},
	})
}
