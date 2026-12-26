package store

import "bright/internal/domain"

func nounsPageSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.NounsPageSetting: {
			"title": "Nouns Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the Nouns page (see and tailor any noun's icon, color, opens-on home, pages, actions, bindings, mode, and missing actions) in the page picker and the page pins. Off: only the palette opens it.",
		},
	}
}
