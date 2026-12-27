package catalog

// pageTabActions are about the tab and the template of a page, not what it says. They have no key of their own.
func pageTabActions() []ActionSpec {
	return []ActionSpec{{
		ID: "page.close_tab", Noun: "page", Verb: "close_tab",
		Title: "Close page tab", Description: "Take the tab of an agent's page off the top bar. The page stays in the list (g v), and its tab comes back when an agent changes it.",
		Tier: "atomic", Mode: "minor.page", ShortLabel: "close tab",
		Params: []ParamSpec{
			{Name: "id", Type: "ref", TargetKind: "page", Required: true, Description: "Page ID or slug"},
		},
	}, {
		ID: "page.cycle_template", Noun: "page", Verb: "cycle_template",
		Title: "Cycle page template", Description: "Lay a custom page out with its next template: stack (one column) or nav (its headings and sections in a list on the left, the text beside it). For record pages, choose a view with the template nav, such as record.nav.",
		Tier: "atomic", Mode: "minor.page", ShortLabel: "template",
		Params: []ParamSpec{
			{Name: "id", Type: "ref", TargetKind: "page", Required: true, Description: "Page ID or slug"},
			{Name: "template", Type: "enum", Enum: []string{"stack", "nav"}, Description: "The template to use. Without it: the next one"},
		},
	}}
}
