package store

import "bright/internal/domain"

func byPaneSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ByPanePageSetting: {
			"title": "By Pane Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the By pane page (what each pane works on, the conversation with it, and what waits there) in the page picker and the page pins. Off: only the palette opens it.",
		},
		domain.ByPaneAllLanesSetting: {
			"title": "All Lanes in By Pane", "value": true, "valueType": "bool", "category": "display",
			"description": "List every lane and task that a pane worked on or leads on the By pane page, the current one first. Off: only the current lane and task.",
		},
		domain.ByPaneTopicRowsSetting: {
			"title": "Topic Rows in By Pane", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the topics of a pane on the By pane page as rows, one below the other. Enter opens a row and shows what was said about it. Off: one line of badges that narrow the conversation.",
		},
	}
}
