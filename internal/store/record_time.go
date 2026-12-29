package store

import "ofam.dev/mabuchii/internal/domain"

func recordTimeSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.RecordTimePropSetting: {
			"title": "Record Time Overlay: Property", "value": "", "valueType": "string", "category": "appearance",
			"description": "Date/time property (such as updatedAt, createdAt, or any noun datetime property) overlaid on the right edge of every record on the page. Empty turns the overlay off.",
		},
		domain.RecordTimeFormatSetting: {
			"title": "Record Time Overlay: Format", "value": domain.RecordTimeFormatRelative, "valueType": "enum", "category": "appearance",
			"options":     []string{domain.RecordTimeFormatRelative, domain.RecordTimeFormatAbsolute},
			"description": "relative: compact age such as 5m ago or 2h ago. absolute: local time in your current timezone.",
		},
	}
}
