package store

// customPageSettings turn the keys of a custom page off.
func customPageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		"ui.custom_page_keys": {
			"title": "Custom Pages Take Keys", "value": true, "valueType": "bool", "category": "display",
			"description": "A cursor on custom pages: J/K go to the next checkbox, tab, section, record, link or command; space ticks, enter opens, and a command is shown and asked for before it runs. Off: the page only scrolls, with all its tabs and sections below each other.",
		},
	}
}
