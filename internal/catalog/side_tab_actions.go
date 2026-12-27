package catalog

// sideTabActions are about the list of pages at the side. page.tabs is the same list for agents.
func sideTabActions() []ActionSpec {
	row := []ParamSpec{{Name: "tab", Type: "string", Description: "A row of the list, as page.tabs names it: a page such as tasks, page:<id>, task:<id> or group:<name>. Without it: the row that has the keys."}}
	return []ActionSpec{
		{
			ID: "page.tabs", Noun: "page", Verb: "tabs", Tier: "atomic", Mode: "normal",
			Title: "List page tabs", ShortLabel: "list tabs",
			Description: "The list of pages as the owner sees it: the main pages, the tasks of the Agents page, the new pages of agents and the pinned pages, with what is new and how many panes work or wait. Also says where the tabs are and how the list is in a wide, middle and small window.",
		},
		{
			ID: "ui.tabs.focus", Surface: WindowOnly, Noun: "ui", Verb: "tabs_focus", Tier: "atomic", Mode: "normal", DefaultKey: "g \\",
			Title: "Go to the list of pages", ShortLabel: "side tabs",
			Description: "Put the keys into the list of pages at the side, or back into the page. When the list is folded or hidden it opens over the page.",
		},
		{
			ID: "ui.tabs.fold", Surface: WindowOnly, Noun: "ui", Verb: "tabs_fold", Tier: "atomic", Mode: "normal", DefaultKey: "g |",
			Title: "Fold or open the list of pages", ShortLabel: "fold tabs",
			Description: "Fold the list of pages at the side to icons, or open it. In a small window it hides the list. Bright keeps it for windows of this size.",
			Params:      []ParamSpec{{Name: "state", Type: "string", Enum: []string{"open", "folded", "hidden"}, Description: "What it becomes. Without it: open, or closed when it is open."}},
		},
		{
			ID: "ui.tabs.open", Surface: WindowOnly, Noun: "ui", Verb: "tabs_open", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "enter",
			Title: "Open a page of the list", ShortLabel: "open", Params: row,
			Description: "Open the page of a row. On a task: the Agents page with only its panes.",
		},
		{
			ID: "ui.tabs.pin", Surface: WindowOnly, Noun: "ui", Verb: "tabs_pin", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "p",
			Title: "Pin or unpin a page of the list", ShortLabel: "pin", Params: row,
			Description: "Pin the page of a row, or take its pin off.",
		},
		{
			ID: "ui.tabs.close", Surface: WindowOnly, Noun: "ui", Verb: "tabs_close", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "x",
			Title: "Close a tab of the list", ShortLabel: "close tab", Params: row,
			Description: "Take the page of an agent out of the list. The page itself stays.",
		},
		{
			ID: "ui.tabs.group", Surface: WindowOnly, Noun: "ui", Verb: "tabs_group", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "space",
			Title: "Open or close a group of the list", ShortLabel: "group", Params: row,
			Description: "Show or hide the tasks under Agents, the new pages or the pinned pages.",
		},
	}
}
