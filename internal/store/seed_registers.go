package store

import (
	"context"
)

func seedRegisterAndPrefixSettings(ctx context.Context, s *Store) error {
	settings := map[string]map[string]any{
		"ui.registers_enabled": {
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
	for id, props := range settings {
		if _, err := ensureCounted(ctx, s, "setting", id, props); err != nil {
			return err
		}
	}
	return nil
}
