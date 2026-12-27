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
			"title":       "Sigils (@ / $ #)",
			"value":       true,
			"valueType":   "bool",
			"category":    "behavior",
			"description": "Show a list while you type a sigil in any textbox: @ paths and attachments, / commands and references (/ref), $ skills, # tags. A sigil counts at the start of a line or after a space. Off: the characters are plain text.",
		},
		"ui.ref_pills": {
			"title":       "References as Pills",
			"value":       true,
			"valueType":   "bool",
			"category":    "behavior",
			"description": "Show references in texts (/ref:task-1234abcd, or just the ID of a record) as pills with the name of the record. In tasks and checklists . and , move the focus to them and enter opens the record. Off: the text stays as it is written.",
		},
		"ui.ref_link_kinds": {
			"title":       "Nouns Whose Text Makes Links",
			"value":       "task, checklist_item, document",
			"valueType":   "string",
			"category":    "behavior",
			"description": "Records of these nouns show the references in their title and body among their linked records, so that . and , can move to them.",
		},
		"ui.input_command_timeout_sec": {
			"title":       "Time for a Command in a Textbox",
			"value":       20,
			"valueType":   "int",
			"category":    "behavior",
			"description": "How long a command may take whose output goes into a textbox (ctrl+x !). After that it is stopped and nothing is inserted.",
		},
	}
}
