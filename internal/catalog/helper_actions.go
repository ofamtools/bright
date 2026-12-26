package catalog

// helperActions show every AI call that Bright makes by itself. None of them has a key of its own.
func helperActions() []ActionSpec {
	number := ParamSpec{Name: "number", Type: "int", Required: true, Description: "The number of the call, as helper.list says"}
	return []ActionSpec{
		{
			ID: "ui.page.helpers", Noun: "ui", Verb: "page_helpers", Tier: "atomic", Mode: "normal",
			Title: "Open Helpers", ShortLabel: "helpers",
			Description: "Open the Helpers page: every AI call that Bright makes by itself, what it was asked, what it answered and how many tokens it used.",
		},
		{
			ID: "helper.list", Answers: true, Noun: "helper", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List Bright's own AI calls", ShortLabel: "AI calls",
			Description: "List the AI calls that Bright makes by itself (summaries, topics, message check): those that run now first, then the last ones, with model, time, tokens and result.",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Enum: []string{"turn_summary", "summary", "topics", "message_check", "helper"}, Description: "Only this kind"},
				{Name: "state", Type: "string", Enum: []string{"running", "done", "failed", "stopped", "unfinished"}, Description: "Only calls that went this way. Unfinished: Bright was closed before the answer came"},
				{Name: "limit", Type: "int", Default: 30, Description: "At most this many"},
			},
		},
		{
			ID: "helper.show", Answers: true, Noun: "helper", Verb: "show", Tier: "atomic", Mode: "normal",
			Title: "Show one of Bright's own AI calls", ShortLabel: "AI call",
			Description: "Show one AI call that Bright made by itself, with the full question and the raw answer while they are kept.",
			Params:      []ParamSpec{number},
		},
		{
			ID: "helper.stop", Noun: "helper", Verb: "stop", Tier: "atomic", Mode: "normal", Destructive: true,
			Title: "Stop an AI call", ShortLabel: "stop",
			Description: "Stop an AI call of Bright that runs now. It is not tried again. Only the owner can stop the check of a message.",
			Params:      []ParamSpec{number},
		},
	}
}
