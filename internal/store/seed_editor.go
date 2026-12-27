package store

func editorSettings() map[string]map[string]any {
	return map[string]map[string]any{
		"editor.structure_first": {
			"title":       "Open Files by Their Structure",
			"value":       true,
			"valueType":   "bool",
			"category":    "editor",
			"description": "The editor opens JSON as a tree and CSV as a table. Off: every file opens as text. tab goes from one view to the next.",
		},
		"editor.vim_keys": {
			"title":       "Vim's : ; and , in the Editor",
			"value":       false,
			"valueType":   "bool",
			"category":    "editor",
			"description": "In the text of a file, : opens Vim's command line and ; and , repeat f and t. Off: these keys do what they do everywhere in Bright.",
		},
		"editor.wrap": {
			"title":       "Wrap Long Lines in the Editor",
			"value":       true,
			"valueType":   "bool",
			"category":    "editor",
			"description": "Show a long line on several rows. Off: the text moves sideways with the cursor.",
		},
		"editor.line_numbers": {
			"title":       "Line Numbers in the Editor",
			"value":       true,
			"valueType":   "bool",
			"category":    "editor",
			"description": "Show the number of each line beside the text.",
		},
	}
}
