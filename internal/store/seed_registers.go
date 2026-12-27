package store

import "bright/internal/domain"

func registerSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.RegistersSetting: {
			"title":       "Vim Registers & Multi-Register Yank/Paste",
			"value":       true,
			"valueType":   "bool",
			"category":    "behavior",
			"description": "Enable Vim-style registers (\"a..z, \"0..9 history, \"@ latest attachment, \"+ clipboard) for yank/paste and ctrl+r insert paste. Off: falls back to single-slot yank.",
		},
		"ui.input_prefixes": {
			"title":       "Universal Input Prefixes (@ / $ #)",
			"value":       true,
			"valueType":   "bool",
			"category":    "behavior",
			"description": "Show live autocomplete popups across all textboxes for @ paths/attachments, / commands, $ skills, and # tags. Off: characters type literally without popups.",
		},
	}
}
