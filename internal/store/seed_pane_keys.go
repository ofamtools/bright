package store

import "bright/internal/domain"

func paneKeySettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ProgramKeysSetting: {
			"title": "Keys as the Program in a Pane Asks", "value": true, "valueType": "bool", "category": "input",
			"description": "A program in a pane can ask for keys that tell more, so that shift+enter makes a new line in Claude and not a submit. Off: every program gets the plain old keys, and shift+enter is enter.",
		},
	}
}
