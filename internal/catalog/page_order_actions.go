package catalog

// pageOrderActions change the order of the list of pages. The page.* ones are for agents and
// the command line, the ui.tabs.* ones are the keys in the list. Both do the same.
func pageOrderActions() []ActionSpec {
	page := ParamSpec{Name: "page", Type: "string", Required: true, Description: "A page or a group of the list: its title, or its ID as page.tabs gives it."}
	tab := ParamSpec{Name: "tab", Type: "string", Description: "A row of the list, as page.tabs names it. Without it: the row that has the keys."}
	const ask = " Change the order only when the owner asks for it."
	return []ActionSpec{
		{
			ID: "page.move", Noun: "page", Verb: "move", Tier: "atomic", Mode: "normal",
			Title: "Move a page of the list", ShortLabel: "move page",
			Description: "Put a page or a whole group somewhere else in the list of pages: bright page move Work --after Feed." + ask,
			Params: []ParamSpec{
				page,
				{Name: "after", Type: "string", Exact: true, Description: "The page or group it goes behind."},
				{Name: "before", Type: "string", Exact: true, Description: "The page or group it goes in front of."},
				{Name: "group", Type: "string", Exact: true, Description: "The group it goes into, as the last page there."},
				{Name: "top", Type: "bool", Description: "To the top of the list. A group goes below the pages that are in no group."},
				{Name: "bottom", Type: "bool", Description: "To the end of the list."},
			},
		},
		{
			ID: "page.hide", Noun: "page", Verb: "hide", Tier: "atomic", Mode: "normal",
			Title: "Hide a page of the list", ShortLabel: "hide page", Params: []ParamSpec{page},
			Description: "Take a page out of the list. It still opens by its own key and by search, and its place is kept. A pinned page loses its pin, a new page of an agent its tab, and a group of the owner its head." + ask,
		},
		{
			ID: "page.unhide", Noun: "page", Verb: "unhide", Tier: "atomic", Mode: "normal",
			Title: "Bring a hidden page back", ShortLabel: "unhide page",
			Description: "Bring a hidden page or group back to its place, or pin a page that is not in the list." + ask,
			Params:      []ParamSpec{page, {Name: "after", Type: "string", Exact: true, Description: "Where a page goes that had no place yet: behind this one."}},
		},
		{
			ID: "page.group", Noun: "page", Verb: "group", Tier: "atomic", Mode: "normal",
			Title: "Make or name a group of pages", ShortLabel: "group pages",
			Description: "Start a group in the list of pages, or give one another name. bright page group Daily --pages Today,Work." + ask,
			Params: []ParamSpec{
				{Name: "name", Type: "string", Required: true, Exact: true, Description: "The name of the group, or - for a line without a name."},
				{Name: "pages", Type: "string", Description: "The pages that go into it, with commas between: Today,Files."},
				{Name: "above", Type: "string", Exact: true, Description: "Instead of pages: start it above this page. The pages below, up to the next group, are in it."},
				{Name: "rename", Type: "string", Exact: true, Description: "The group that gets this name."},
			},
		},
		{
			ID: "page.ungroup", Noun: "page", Verb: "ungroup", Tier: "atomic", Mode: "normal",
			Title: "Take the head of a group away", ShortLabel: "ungroup", Params: []ParamSpec{{Name: "group", Type: "string", Required: true, Exact: true, Description: "The group. Its pages stay in the list."}},
			Description: "Take a group out of the list of pages. Its pages stay where they are." + ask,
		},
		{
			ID: "page.order", Noun: "page", Verb: "order", Tier: "atomic", Mode: "normal",
			Title: "Order of the pages as text", ShortLabel: "page order",
			Description: "Give the order of the list of pages as text, one line for each row. set writes all of it, reset goes back to Bright's own order." + ask,
			Params: []ParamSpec{
				{Name: "set", Type: "string", Description: "The whole order: tasks, page:<id>, = Name for a group, = for a line, - tasks for a hidden page."},
				{Name: "reset", Type: "bool", Description: "Back to Bright's own order. Pins stay."},
			},
		},
		{
			ID: "page.take_back", Noun: "page", Verb: "take_back", Tier: "atomic", Mode: "normal",
			Title: "Take back your last change of the list", ShortLabel: "take back",
			Description: "Take back the last change of the list of pages that the owner made with keys or the mouse. What agents changed since then stays.",
		},
		{
			ID: "ui.page.place", Surface: WindowOnly, Noun: "ui", Verb: "page_place", Tier: "atomic", Mode: "normal",
			Title: "Open the page with a number", ShortLabel: "page by number",
			Description: "Open the page that shows this number in the list of pages now, as g 1 to g 9 do. The owner can move pages, so an agent opens a page by its name with ui.page.goto.",
			Params:      []ParamSpec{{Name: "place", Type: "string", Required: true, Enum: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9"}}},
		},
		{
			ID: "ui.tabs.move", Surface: WindowOnly, Noun: "ui", Verb: "tabs_move", Tier: "atomic", Mode: "minor.side_tabs",
			Title: "Move a page of the list up or down", ShortLabel: "move",
			Description: "Move the row that has the keys by one line of the list, or a group past the next one.",
			Params: []ParamSpec{tab,
				{Name: "delta", Type: "int", Default: 1, Description: "1 is down or right, -1 is up or left."},
				{Name: "count", Type: "int", Description: "How many times."}},
		},
		{
			ID: "ui.tabs.new_group", Surface: WindowOnly, Noun: "ui", Verb: "tabs_new_group", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "N", When: "ownOrder",
			Title: "Start a group of pages", ShortLabel: "group", Params: []ParamSpec{tab},
			Description: "Start a group above the row that has the keys and ask for its name. The rows below, up to the next group, are in it. Without a name it is a line.",
		},
		{
			ID: "ui.tabs.rename", Surface: WindowOnly, Noun: "ui", Verb: "tabs_rename", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "e", When: "tabsRow==head && ownOrder",
			Title: "Give a group of pages another name", ShortLabel: "name", Params: []ParamSpec{tab},
			Description: "Ask for another name of the group that has the keys.",
		},
		{
			ID: "ui.tabs.hide", Surface: WindowOnly, Noun: "ui", Verb: "tabs_hide", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "-", When: "ownOrder",
			Title: "Hide a page of the list", ShortLabel: "hide", Params: []ParamSpec{tab},
			Description: "Take the row that has the keys out of the list. A pinned page loses its pin, a new page its tab, a group of yours its head.",
		},
		{
			ID: "ui.tabs.hidden", Surface: WindowOnly, Noun: "ui", Verb: "tabs_hidden", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "+", When: "ownOrder",
			Title: "Show hidden pages", ShortLabel: "hidden",
			Description: "The pages and groups that are not in the list, to bring one back, and the way back to Bright's own order.",
		},
		{
			ID: "ui.tabs.take_back", Surface: WindowOnly, Noun: "ui", Verb: "tabs_take_back", Tier: "atomic", Mode: "minor.side_tabs", DefaultKey: "u", When: "ownOrder",
			Title: "Take back in the list of pages", ShortLabel: "take back",
			Description: "Take back your own last change of the list, also when an agent saved something after it. When there is none, u takes back the last change of anything, as everywhere.",
		},
	}
}
