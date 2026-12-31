package store

import "ofam.dev/mabuchii/internal/domain"

func updateSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ResumeAfterUpdateSetting: {
			"title": "Update: Come Back to the Same Place", "value": true, "valueType": "bool", "category": "navigation",
			"description": "After an update Mabuchii opens where you were: the page with its filters, its selected row and what was open, the way back, the search and the text that you were writing. Off: it opens on Focus. A start of your own always does.",
		},
		domain.UpdateBadgeSetting: {
			"title": "Update: Sign in the Top Row", "value": domain.UpdateBadgeAnimated, "valueType": "enum", "category": "appearance",
			"options":     []string{domain.UpdateBadgeAnimated, domain.UpdateBadgeGradient, domain.UpdateBadgePlain, domain.UpdateBadgeOff},
			"description": "The name \"mabuchii\" in the top row while a newer version is installed than the app or the daemon that you are running. animated: many colours that move slowly. gradient: the same colours, standing still. plain: amber. off: it stays as it is.",
		},
	}
}
