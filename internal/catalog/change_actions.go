package catalog

// changeActions are for the What's new page: one record per line of a release.
func changeActions() []ActionSpec {
	id := ParamSpec{Name: "id", Type: "ref", TargetKind: "change", Required: true, Description: "The change, such as v0.3.86-2 (version and place in the changelog)"}
	return []ActionSpec{
		{
			ID: "change.check", Noun: "change", Verb: "check", Tier: "atomic", Mode: "normal",
			Title: "Check the changes of a release", ShortLabel: "check changes",
			Description: "Name the changes of the newest version in the changelog that say neither which keys to press nor what to look at. Run it before a release; it fails when it finds one. It changes nothing.",
			Params: []ParamSpec{
				{Name: "version", Type: "string", Description: "Version to check (default: the newest in the changelog)"},
			},
		},
		{
			ID: "change.mark", Noun: "change", Verb: "mark", Tier: "atomic", Mode: "normal",
			Title: "Mark a change", ShortLabel: "mark change",
			Description: "Say that a change is seen, works or is broken, or make it new again. Broken needs a note and makes a linked task from it.",
			Params: []ParamSpec{
				id,
				{Name: "state", Type: "string", Required: true, Enum: []string{"new", "seen", "works", "broken"}, Description: "The mark"},
				{Name: "note", Type: "string", Description: "One line: what is broken (needed for broken), or anything to remember"},
			},
		},
		{
			ID: "ui.page.whatsnew", Surface: WindowOnly, Noun: "ui", Verb: "page_whatsnew", Tier: "atomic", Mode: "normal",
			Title: "Open What's new", ShortLabel: "what's new",
			Description: "Open the What's new page: what each release changed, how to get there and which keys to try.",
		},
		{
			ID: "ui.page.release", Surface: WindowOnly, Noun: "ui", Verb: "page_release", Tier: "atomic", Mode: "normal",
			Title: "Open a release", ShortLabel: "release",
			Description: "Open the page of one release: its changes, and the keys, settings, actions, pages and nouns that are new or different, each usable there.",
			Params: []ParamSpec{
				{Name: "version", Type: "string", Description: "Version such as v0.3.86 (default: the one you are running)"},
			},
		},
		{
			ID: "ui.change.try", Surface: WindowOnly, Noun: "change", Verb: "try", Tier: "high", Mode: "normal",
			Title: "Take me there", ShortLabel: "take me there",
			Description: "Open the page a change is on and keep its steps on the screen in a small strip that ticks off the keys you press.",
			Params:      []ParamSpec{id},
		},
		{
			ID: "ui.change.steps_close", Surface: WindowOnly, Noun: "change", Verb: "steps_close", Tier: "atomic", Mode: "normal", DefaultKey: "_",
			Title: "Close the steps strip", ShortLabel: "close steps",
			Description: "Close the strip with the steps of a What's new entry.",
		},
	}
}
