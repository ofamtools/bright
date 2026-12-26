package store

import "bright/internal/domain"

func helperSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.HelpersPageSetting: {
			"title": "Helpers Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the Helpers page (every AI call that Bright makes by itself) in the page picker, the page pins and the tabs. Off: only the palette opens it.",
		},
		domain.HelperOrderSetting: helperOrderSetting(),
		domain.AITextDaysSetting: {
			"title": "Helpers: Keep Texts for Days", "value": 30, "valueType": "int", "category": "agents",
			"description": "How long Bright keeps the full question and answer of its own AI calls. After that only who, when, model, tokens and result stay. 0 keeps no texts. The text of a message that was checked is never kept.",
		},
	}
}
