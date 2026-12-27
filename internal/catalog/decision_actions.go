package catalog

// decisionActions are what agents and the owner do with decisions. The question.* actions
// with the same verbs still work for both.
func decisionActions() []ActionSpec {
	id := ParamSpec{Name: "id", Type: "ref", TargetKind: "decision", Required: true}
	return []ActionSpec{
		{
			ID: "decision.ask", Noun: "decision", Verb: "ask", Tier: "atomic", Mode: "normal",
			Title: "Ask the owner to decide", ShortLabel: "ask decision",
			Description: "Ask the owner for a decision: what it is about in details, the choices, and the one you suggest. The answer is typed into your pane. For several at once, give questions.",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Description: "What the owner has to decide, as a question"},
				{Name: "details", Type: "string", Description: "Markdown: a short explanation of what you ask and in what context, and what each option means. Format any file, .md doc, directory, or browser-viewable URL refs as Markdown links ([label](path/or/url) — never bare backticked filenames) so they open in bright web and browsers."},
				{Name: "choices", Type: "json", Multiple: true, Description: "The options, one flag for each"},
				{Name: "recommended", Type: "string", Description: "The option you suggest, word for word as in choices"},
				{Name: "several", Type: "bool", Description: "More than one option may be picked"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "laneId", Type: "ref", TargetKind: "lane"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "The run that waits for it"},
				{Name: "queueEntryId", Type: "ref", TargetKind: "queue_entry", Description: "What waits in a queue until it is decided"},
				{Name: "groupId", Type: "string", Description: "Same for decisions that belong together"},
				{Name: "groupTitle", Type: "string", Description: "Heading of the group"},
				{Name: "questions", Type: "json", Description: "Several decisions as one group: objects with title, details, choices, recommended, several"},
			},
		},
		{
			ID: "decision.answer", Noun: "decision", Verb: "answer", Tier: "high", Mode: "minor.decision", DefaultKey: "a",
			Title: "Answer a decision", ShortLabel: "answer", When: "focusedKind==decision",
			Description: "Save the answer and type it into the pane of the waiting agent. Give the text, the picked options, notes, or a mix.",
			Params: []ParamSpec{
				id,
				{Name: "answer", Type: "string", Description: "The answer as text"},
				{Name: "picked", Type: "json", Description: "The picked options"},
				{Name: "notes", Type: "string", Description: "What the owner adds in their own words"},
			},
		},
		{
			ID: "decision.dismiss", Noun: "decision", Verb: "dismiss", Tier: "atomic", Mode: "minor.decision", DefaultKey: "x",
			Title: "Dismiss a decision", ShortLabel: "dismiss", When: "focusedKind==decision",
			Description: "Close a decision without an answer.", Params: []ParamSpec{id},
		},
		{
			ID: "decision.reopen", Noun: "decision", Verb: "reopen", Tier: "atomic", Mode: "minor.decision",
			Title: "Open a decision again", ShortLabel: "open again",
			Description: "Make an answered or dismissed decision wait for an answer again. The old answer stays until there is a new one.", Params: []ParamSpec{id},
		},
	}
}
