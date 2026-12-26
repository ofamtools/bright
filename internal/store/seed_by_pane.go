package store

import "bright/internal/domain"

func byPaneSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ByPanePageSetting: {
			"title": "By Pane Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the By pane page (what each pane works on, the conversation with it, and what waits there) in the page picker and the page pins. Off: only the palette opens it.",
		},
	}
}
