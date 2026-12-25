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
		"agent.hooks": {
			"title":       "Agent Hooks",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Let setup add hooks to Claude Code, Codex and Gemini CLI, so that a turn holds the exact prompt and the whole answer. Off: setup adds none; `bright setup purge` removes them.",
		},
	})
	maps.Copy(all, gitSettings())
	return all
}
