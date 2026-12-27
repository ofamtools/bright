package store

import "bright/internal/domain"

func byPaneSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ByPanePageSetting: {
			"title": "By Pane Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the By pane page (what each pane works on, the conversation with it, and what waits there) in the page picker and the page pins. Off: only the palette opens it.",
		},
		domain.ByPaneStandardPageSetting: {
			"title": "By Pane at Position 2 in Navigation", "value": true, "valueType": "bool", "category": "display",
			"description": "Place the By pane page as a standard page at position 2 in navigation (right after Focus). Off: keep By pane out of the standard numbered pages (only in the page picker and page pins).",
		},
		domain.ByPaneTerminalDrawerSetting: {
			"title": "Live Terminal Drawer in By Pane", "value": true, "valueType": "bool", "category": "display",
			"description": "Allow opening the selected pane's live terminal window as a toggleable drawer right on the By pane page (v toggles, enter/i attaches, ctrl+a d detaches). Off: hide the drawer and jump to Agents with a.",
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
