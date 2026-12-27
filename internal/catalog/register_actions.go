package catalog

func registerActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "register.list", Noun: "register", Verb: "list",
			Title: "List registers", Description: "List all populated Vim-style registers (unnamed, yank, attachment @, named a-z, history 1-9).",
			Tier: "atomic", Mode: "normal", ShortLabel: "list registers",
		},
		{
			ID: "register.show", Noun: "register", Verb: "show", Single: true,
			Title: "Show register", Description: "Inspect the content stored in a single register (e.g. @, 0, 1, a, +).",
			Tier: "atomic", Mode: "normal", ShortLabel: "show register",
			Params: []ParamSpec{
				{Name: "register", Type: "string", Default: "\"", Description: "Register name (\", 0-9, a-z, @, +)"},
			},
		},
		{
			ID: "register.set", Noun: "register", Verb: "set", Single: true,
			Title: "Set register", Description: "Write text or an attachment path into a Vim-style register.",
			Tier: "atomic", Mode: "normal", ShortLabel: "set register",
			Params: []ParamSpec{
				{Name: "register", Type: "string", Default: "\"", Description: "Target register (\", 0-9, a-z, A-Z append, @)"},
				{Name: "text", Type: "string", Required: true, Description: "Text or attachment path to store"},
				{Name: "kind", Type: "string", Enum: []string{"text", "attachment", "file", "record"}, Default: "text", Description: "Register entry kind"},
				{Name: "label", Type: "string", Description: "Optional human-readable label"},
			},
		},
		{
			ID: "register.clear", Noun: "register", Verb: "clear",
			Title: "Clear registers", Description: "Clear one register or all registers when omitted.",
			Tier: "atomic", Mode: "normal", ShortLabel: "clear registers",
			Params: []ParamSpec{
				{Name: "register", Type: "string", Description: "Optional register name to clear (empty clears all)"},
			},
		},
		{
			ID: "register.pick", Noun: "register", Verb: "pick",
			Title: "Pick register", Description: "Open fuzzy register picker (or quick insert-mode register paste) to paste yanked items, history, or attachments.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g \"", ShortLabel: "registers",
			Params: []ParamSpec{
				{Name: "register", Type: "string", Description: "Optional explicit register to paste directly"},
				{Name: "quick", Type: "bool", Default: false, Description: "Enter single-key register insert prompt before opening picker"},
			},
		},
		{
			ID: "input.submode", Noun: "input", Verb: "submode",
			Title: "Insert / modal actions sub-mode", Description: "Trigger the insert/modal action sub-mode (ctrl+x) for file picker, context insertion, registers, and prefix completions.",
			Tier: "atomic", Mode: "insert", ShortLabel: "insert actions",
		},
		{
			ID: "input.pick_file", Noun: "input", Verb: "pick_file",
			Title: "Pick file into input", Description: "Call up the File Picker modal from insert mode or any modal/textbox and insert selected @path mentions.",
			Tier: "atomic", Mode: "insert", ShortLabel: "pick file",
		},
		{
			ID: "input.insert_context", Noun: "input", Verb: "insert_context",
			Title: "Insert from context", Description: "Open a fuzzy context picker from insert mode or any modal/textbox to insert a document, link, snippet, attachment, or context item.",
			Tier: "atomic", Mode: "insert", ShortLabel: "insert context",
		},
		{
			ID: "input.complete_prefix", Noun: "input", Verb: "complete_prefix",
			Title: "Trigger input prefix autocomplete", Description: "Trigger universal input prefix autocomplete (@ paths, / commands, $ skills, # tags) in the active textbox.",
			Tier: "atomic", Mode: "insert", ShortLabel: "prefix autocomplete",
			Params: []ParamSpec{
				{Name: "prefix", Type: "string", Enum: []string{"@", "/", "$", "#"}, Description: "Prefix sigil to trigger (@, /, $, #)"},
			},
		},
	}
}
