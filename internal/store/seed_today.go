package store

import (
	"maps"

	"bright/internal/domain"
)

// allSettings is every seeded setting.
func allSettings() map[string]map[string]any {
	all := defaultSettings()
	maps.Copy(all, map[string]map[string]any{
		domain.IncludeSubtasksSetting: {
			"title":       "Today Includes Subtasks",
			"value":       true,
			"valueType":   "bool",
			"category":    "tasks",
			"description": "Count every subtask of a task marked for Today as on Today too, at any depth.",
		},
	})
	return all
}
