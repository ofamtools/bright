package catalog

// searchActions are the two ways a text typed after / can work: as a filter or as a search.
func searchActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.search_style.toggle", Surface: WindowOnly, Noun: "ui", Verb: "toggle_search_style",
			Title: "Search or filter", ShortLabel: "search or filter", Tier: "atomic", Mode: "insert", When: "filterByMode",
			Description: "Change what a typed text does in every list, page and dialog: filter hides the rows that do not match, search keeps all rows, marks the matches and lets n and N go through them.",
			Params: []ParamSpec{
				{Name: "style", Type: "string", Enum: []string{"filter", "search"}, Description: "The style to use (default: the other one)"},
			},
		},
		{
			ID: "ui.search.step", Surface: WindowOnly, Noun: "ui", Verb: "step_match",
			Title: "Go to the next match", ShortLabel: "next match", Tier: "atomic", Mode: "normal", When: "finding",
			Description: "Move the cursor to the next or previous row that matches the typed text, and round at the ends.",
			Params: []ParamSpec{
				{Name: "delta", Type: "int", Description: "How many matches to go: 1 is the next, -1 the previous (default 1)"},
				{Name: "count", Type: "int", Description: "Go this many times as far (default 1)"},
			},
		},
	}
}
