package catalog

// pageTabActions are about the tab of a page, not the page. They have no key of their own.
func pageTabActions() []ActionSpec {
	return []ActionSpec{{
		ID: "page.close_tab", Noun: "page", Verb: "close_tab",
		Title: "Close page tab", Description: "Take the tab of an agent's page off the top bar. The page stays in the list (g v), and its tab comes back when an agent changes it.",
		Tier: "atomic", Mode: "minor.page", ShortLabel: "close tab",
		Params: []ParamSpec{
			{Name: "id", Type: "ref", TargetKind: "page", Required: true, Description: "Page ID or slug"},
		},
	}}
}
