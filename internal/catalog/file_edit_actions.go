package catalog

// fileEditActions edit what is in a file, by a person in the editor or by an agent.
func fileEditActions() []ActionSpec {
	path := ParamSpec{Name: "path", Type: "string", Required: true, Description: "A whole path, from / or ~/"}
	return []ActionSpec{
		{
			ID: "file.edit", Noun: "file", Verb: "edit", Tier: "mid", Mode: "minor.file",
			DefaultKey: "i", ShortLabel: "edit file", When: "focusedKind==file",
			Title:       "Edit file in Bright",
			Description: "Open a file in Bright's editor: JSON as a tree, CSV as a table, Markdown as text with an outline, and all of them as text with Vim keys. A file that is not there is made when you save.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "file", AllowNew: true, Description: "Tracked file ID"},
				{Name: "path", Type: "string", Description: "Filesystem path (supports ~)"},
			},
		},
		{
			ID: "file.write", Noun: "file", Verb: "write", Tier: "atomic", Mode: "normal", Destructive: true,
			Title: "Write a text file", ShortLabel: "write file",
			Description: "Give a file a new text in one move, so that who reads it sees the old one or the new one. With expect it is refused when the file was changed in between.",
			Params: []ParamSpec{
				path,
				{Name: "text", Type: "string", Required: true, KeepEmpty: true, Description: "The whole text"},
				{Name: "expect", Type: "string", Description: "The SHA-256 of the text that you read, or none if there must be no file yet. Without it nothing is checked"},
			},
		},
		{
			ID: "file.query", Noun: "file", Verb: "query", Tier: "atomic", Mode: "normal",
			Title: "Find values in a JSON file", ShortLabel: "query file",
			Description: "The values at a path of a JSON or JSON Lines file, each with its own path: orders[0].id, orders[].id, orders[-1], ..id for any level, or orders[state=open].",
			Params:      []ParamSpec{path, {Name: "at", Type: "string", Default: "$", Description: "The path; $ is the whole file"}},
		},
		{
			ID: "file.set_value", Noun: "file", Verb: "set_value", Tier: "atomic", Mode: "normal", Destructive: true,
			Title: "Change a value in a JSON file", ShortLabel: "set value",
			Description: "Give the one value at a path of a JSON or JSON Lines file a new one. All else in the file stays as it was typed.",
			Params: []ParamSpec{
				path,
				{Name: "at", Type: "string", Required: true, Description: "The path of one value, such as orders[0].state"},
				{Name: "value", Type: "string", Required: true, KeepEmpty: true, Description: "JSON, or a plain text for a string"},
			},
		},
	}
}
