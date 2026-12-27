package catalog

import "slices"

// viewActions change what a card or page shows, one slot of a view at a time.
func viewActions() []ActionSpec {
	view := ParamSpec{Name: "view", Type: "ref", TargetKind: "view", Required: true, Description: "The view, such as repo.show"}
	slot := ParamSpec{Name: "slot", Type: "string", Description: "The slot, as view.slots names it: title, worktrees.branch, or 2.3 for the third part of the second"}
	content := []ParamSpec{
		{Name: "value", Type: "string", Description: "Show a property: title, taskId.title or @label. \"response|summary\" is the first that has a value"},
		{Name: "text", Type: "string", Description: "Show a text with values in it: \"{icon|@icon} {kind}\""},
		{Name: "parts", Type: "json", Description: "Show several things: a list of slots, such as [{\"value\":\"status\"},{\"text\":\"by {paneId.title}\"}]"},
		{Name: "use", Type: "string", Description: "Draw another view here, by its ID"},
		{Name: "show", Type: "string", Description: "What to draw it with: text, badge, glyph, count, spots, markdown, rule, dots, or line, stack and section, which hold parts"},
		{Name: "when", Type: "string", Description: "Show it only when this holds: status==blocked && !archived"},
		{Name: "each", Type: "json", Description: "Repeat it: linked, tags, history and so on, or a query such as {\"kind\":\"lane\",\"filters\":{\"taskId\":\"$id\"}}"},
		{Name: "style", Type: "string", Description: "How it looks: \"color=amber bold width=12\". What you do not name stays; \"color=\" takes one off"},
		{Name: "on", Type: "json", Description: "What enter does there: {\"enter\":\"task.cycle_status\"}"},
		{Name: "name", Type: "string", Exact: true, Description: "A name for the slot"},
	}
	where := []ParamSpec{
		{Name: "into", Type: "string", Description: "Put it at the end of this slot (default: at the end of the view)"},
		{Name: "before", Type: "string", Description: "Put it before this slot"},
		{Name: "after", Type: "string", Description: "Put it after this slot"},
	}
	action := func(verb, title, short, tier, description string, params ...[]ParamSpec) ActionSpec {
		return ActionSpec{
			ID: "view." + verb, Noun: "view", Verb: verb, Tier: tier, Mode: "normal",
			Title: title, ShortLabel: short, Description: description, Params: slices.Concat(params...),
		}
	}
	only := func(p ...ParamSpec) []ParamSpec { return p }
	edit := action("edit", "Edit a view in your editor", "edit view", "high",
		"Open a view as JSON in $VISUAL or $EDITOR. It is checked and saved when you close the editor; after an error your text stays and opens again.", only(view))
	edit.Surface = WindowWithBackendFallback
	return []ActionSpec{
		action("list", "List views", "views", "atomic",
			"Every view with its noun and shape, where it is used, and whether it was changed from the built-in one."),
		action("slots", "List the slots of a view", "slots", "atomic",
			"What a card or page shows, spot by spot: the address of each slot, what it shows now, when, and its style. Slots of a view that it uses are listed too. With a slot: that one, and all it could show.",
			only(view, slot)),
		action("set", "Change a slot of a view", "change slot", "atomic",
			"Change what one spot of a card or page shows, or several at once with slot=value. It is checked first, shows at once in open windows, and can be undone.",
			only(view, slot), content, only(
				ParamSpec{Name: "clear", Type: "string", Description: "Take these off the slot: \"when,style\""},
				ParamSpec{Name: "props", Type: "json", Description: "Several slots at once: {\"title\":\"response|summary\",\"note\":\"by {paneId.title}\"}. A text with { } is a text, anything else a property. An object gives all keys of a slot"},
			)),
		action("add_slot", "Add a slot to a view", "add slot", "atomic",
			"Put a new spot into a card or page.", only(view), where, content),
		action("move_slot", "Move a slot of a view", "move slot", "atomic",
			"Put a spot of a card or page somewhere else, with all that is in it.", only(view, slot), where),
		action("remove_slot", "Remove a slot from a view", "remove slot", "atomic",
			"Take a spot out of a card or page, with all that is in it. Undo or view.reset brings it back.", only(view, slot)),
		action("reset", "Reset a view", "reset view", "atomic",
			"Put a built-in view, or one slot of it, back to how it came. It can be undone.", only(view, slot)),
		action("export", "Print a view", "print view", "atomic",
			"The view as JSON, one slot on each line, for view.apply.", only(view)),
		action("apply", "Apply a view from JSON", "apply view", "atomic",
			"Save a view from JSON as view.export prints it. It is checked first. When the view has changed since the export (the mark in the JSON), nothing is overwritten; without a mark it is not compared. An ID that is not there yet makes a new view.",
			only(
				ParamSpec{Name: "file", Type: "file", Description: "A file with the JSON"},
				ParamSpec{Name: "content", Type: "json", Stdin: true, Description: "The JSON itself. On the command line, - reads it from standard input"},
				ParamSpec{Name: "view", Type: "string", Description: "The ID to save it as (default: the one in the JSON)"},
			)),
		edit,
		{
			ID: "view.open", Surface: WindowWithBackendFallback, Noun: "view", Verb: "open", Tier: "high", Mode: "normal", DefaultKey: "g E",
			Title: "Open the view of what is in front", ShortLabel: "its view",
			Description: "Open the page of the view that draws the record page or the card in front of you, to change what it shows. With a kind (and a shape): the view of that noun. Outside a window it lists the slots.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "The noun whose view to open"},
				{Name: "shape", Type: "string", Description: "Which of its views, such as card. Without it: show, the record page. view.list has the shapes of every noun"},
				{Name: "view", Type: "ref", TargetKind: "view", Exact: true, Description: "This view, whatever is in front"},
			},
		},
		{
			ID: "ui.view.change_slot", Surface: WindowOnly, Noun: "view", Verb: "change_slot", Tier: "high", Mode: "normal",
			Title: "Change a slot", ShortLabel: "change slot",
			Description: "Open the list of what you can do with one slot of a view: another property, a text, a style, move, remove, reset.",
			Params:      []ParamSpec{view, slot},
		},
		{
			ID: "ui.view.try_on", Surface: WindowOnly, Noun: "view", Verb: "try_on", Tier: "atomic", Mode: "normal",
			Title: "Show a record with a view", ShortLabel: "try view",
			Description: "Open a record's page drawn with this view, without choosing it for the noun.",
			Params: []ParamSpec{view,
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "The noun of the record"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true, Description: "The record"},
			},
		},
	}
}
