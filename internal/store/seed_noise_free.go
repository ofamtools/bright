package store

// Settings controlling the per-pane Noise-Free chat view on [3] Agents.
const (
	SettingPaneNoiseFreeDefault   = "ui.pane_noise_free_default"
	SettingPaneNoiseFreePrompts   = "ui.pane_noise_free_prompts"
	SettingPaneNoiseFreeResponses = "ui.pane_noise_free_responses"
	SettingPaneNoiseFreeArtifacts = "ui.pane_noise_free_artifacts"
	SettingPaneNoiseFreeTools     = "ui.pane_noise_free_tools"
	SettingPaneNoiseFreeThinking  = "ui.pane_noise_free_thinking"
)

func noiseFreeSettings() map[string]map[string]any {
	return map[string]map[string]any{
		SettingPaneNoiseFreeDefault: {
			"title":       "Noise-Free Pane View Default",
			"value":       false,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Open agent panes in Noise-Free chat view by default (toggle any pane with N).",
		},
		SettingPaneNoiseFreePrompts: {
			"title":       "Noise-Free: Show Prompts",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Show user prompt blocks in Noise-Free pane view.",
		},
		SettingPaneNoiseFreeResponses: {
			"title":       "Noise-Free: Show Responses",
			"value":       true,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Show agent response blocks in Noise-Free pane view.",
		},
		SettingPaneNoiseFreeArtifacts: {
			"title":       "Noise-Free: Show Artifacts",
			"value":       false,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Show captured artifacts boxes in Noise-Free pane view.",
		},
		SettingPaneNoiseFreeTools: {
			"title":       "Noise-Free: Show Tools & Commands",
			"value":       false,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Show tool calls, command results, and touched files in Noise-Free pane view.",
		},
		SettingPaneNoiseFreeThinking: {
			"title":       "Noise-Free: Show Thinking",
			"value":       false,
			"valueType":   "bool",
			"category":    "agents",
			"description": "Show model thinking blocks in Noise-Free pane view.",
		},
	}
}
