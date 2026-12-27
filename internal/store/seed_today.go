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
		domain.TodayViewsSetting: {
			"title":       "Tasks Today Filter Views",
			"value":       true,
			"valueType":   "bool",
			"category":    "tasks",
			"description": "Show switchable Assigned and Created & Modified views on Tasks Today (Y), Today page/modal (g y / g Y), Task drawer, and Inspector.",
		},
		"ui.prototypes_work_pages_first": {
			"title":       "Work Pages First on Prototypes",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show the Work pages tab first on the Prototypes page and open the page on it.",
		},
		"ui.nouns_packed_sections": {
			"title":       "Missing Actions Right Below Actions",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "On the Nouns page, show Missing actions right below the last action. Off: keep them at the bottom of the page.",
		},
		"agent.hooks": {
			"title":       "Agent Hooks",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Let setup add hooks to Claude Code, Codex and Gemini CLI, so that a turn holds the exact prompt and the whole answer. Off: setup adds none; `bright setup purge` removes them.",
		},
		"ui.dot_pill_blocks": {
			"title":       "Legacy Pill Blocks for Dots",
			"value":       false,
			"valueType":   "bool",
			"category":    "appearance",
			"description": "Draw linked Dots as legacy 3-cell filled pill blocks separated by spaces. Off (default): compact 1-cell foreground-colored noun icons with no gaps, reserving background fill for focused or alert statuses.",
		},
	})
	maps.Copy(all, gitSettings())
	maps.Copy(all, fileSettings())
	maps.Copy(all, querySettings())
	maps.Copy(all, compositionSettings())
	maps.Copy(all, codeFileSettings())
	maps.Copy(all, editorSettings())
	maps.Copy(all, registerSettings())
	maps.Copy(all, ghSettings())
	maps.Copy(all, noiseFreeSettings())
	maps.Copy(all, activePaneSettings())
	maps.Copy(all, messageSettings())
	maps.Copy(all, tasksRenderSettings())
	maps.Copy(all, artifactSettings())
	maps.Copy(all, turnTextSettings())
	maps.Copy(all, checklistSettings())
	maps.Copy(all, coordinationSettings())
	maps.Copy(all, queuesPageSettings())
	maps.Copy(all, customPageSettings())
	maps.Copy(all, changeSettings())
	maps.Copy(all, decisionSettings())
	maps.Copy(all, byPaneSettings())
	maps.Copy(all, pullSettings())
	maps.Copy(all, pipelinesPageSettings())
	maps.Copy(all, homeSettings())
	maps.Copy(all, nounsPageSettings())
	maps.Copy(all, tagPageSettings())
	maps.Copy(all, paneKeySettings())
	maps.Copy(all, topicSettings())
	maps.Copy(all, summarySettings())
	maps.Copy(all, historySettings())
	maps.Copy(all, systemSettings())
	maps.Copy(all, helperSettings())
	maps.Copy(all, projectColorSettings())
	maps.Copy(all, pageTabSettings())
	maps.Copy(all, sideTabSettings())
	maps.Copy(all, pageOrderSettings())
	maps.Copy(all, resultSettings())
	maps.Copy(all, decisionNewsSettings())
	maps.Copy(all, updateSettings())
	maps.Copy(all, recordTimeSettings())
	maps.Copy(all, offLimitsSettings())
	maps.Copy(all, promptLaunchSettings())
	maps.Copy(all, settingsInFiles())
	describeSettingValues(all)
	return all
}
