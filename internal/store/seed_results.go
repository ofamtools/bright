package store

import "bright/internal/domain"

func resultSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ActionResultsSetting: {
			"title": "Show What Actions Answer", "value": true, "valueType": "bool", "category": "display",
			"description": "An action that you run for its answer, such as List panes, opens a page with it: a list or a text. Off: only the status line says how many there are.",
		},
	}
}
