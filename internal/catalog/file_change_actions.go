package catalog

// fileChangeActions change a file whole.
func fileChangeActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "file.add_texts", Noun: "file", Verb: "add_texts", Tier: "atomic", Mode: "normal",
			Title: "Put texts into a file", ShortLabel: "add texts",
			Description: "Put texts at the start or the end of a file, each on a line of its own. Many may do it at once: no text is lost. A text that is there already, in the same words, is not added again. A file that is not there is made.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true, Description: "A whole path, from / or ~/"},
				{Name: "texts", Type: "json", Required: true, Description: "A list of texts"},
				{Name: "at", Type: "string", Enum: []string{"start", "end"}, Default: "end"},
			},
		},
		{
			ID: "file.replace", Noun: "file", Verb: "replace", Tier: "atomic", Mode: "normal", Destructive: true,
			Title: "Put a file in place of another", ShortLabel: "replace file",
			Description: "Put a copy of a file in place of another in one move, and keep the old one. Done twice, it changes nothing the second time. A program is not replaced by a file that can not run.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true, Description: "A whole path, from / or ~/"},
				{Name: "with", Type: "string", Required: true, Description: "The new file"},
				{Name: "keep", Type: "string", Description: "Where the old one goes (default: beside it, with .old)"},
			},
		},
	}
}
