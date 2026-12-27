package catalog

// byPaneActions open the By pane page. It has no key of its own.
func byPaneActions() []ActionSpec {
	return []ActionSpec{{
		ID: "ui.page.by_pane", Surface: WindowOnly, Noun: "ui", Verb: "page_by_pane", Tier: "atomic", Mode: "normal",
		Title: "Open By pane", ShortLabel: "by pane",
		Description: "Open the By pane page: what each pane works on, the conversation with it one exchange at a time, and badges for what waits there.",
	}}
}
