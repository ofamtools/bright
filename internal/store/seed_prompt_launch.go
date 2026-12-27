package store

import (
	"context"
	"errors"

	"bright/internal/domain"
)

// SettingPromptLaunchPicker controls whether user-invoked actions that kick off a
// prompt open the horizontal profile, project & cwd icon-strip launch picker.
const SettingPromptLaunchPicker = "ui.prompt_launch_picker"

func promptLaunchSettings() map[string]map[string]any {
	return map[string]map[string]any{
		SettingPromptLaunchPicker: {
			"title":       "Prompt Launch Profile/Project/Cwd Picker",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show the horizontal noun-icon picker for profile, project, and working directory before any user-invoked action kicks off a prompt.",
		},
	}
}

// seedPromptLaunchSchemas upgrades existing databases with the optional icon/color fields
// on `profile`, usage tracking fields on `dir`, and `profileId` link on `pane`.
func seedPromptLaunchSchemas(ctx context.Context, s *Store) error {
	return errors.Join(
		addProperties(ctx, s, "profile", []map[string]any{
			{"name": "icon", "type": string(domain.PropString)},
			{"name": "color", "type": string(domain.PropEnum), "options": domain.ProjectColorOptions()},
		}),
		addProperties(ctx, s, "dir", []map[string]any{
			{"name": "useCount", "type": string(domain.PropInt), "default": 0},
			{"name": "lastUsedAt", "type": string(domain.PropDateTime)},
		}),
		addProperties(ctx, s, "pane", []map[string]any{
			{"name": "profileId", "type": string(domain.PropRef), "targetKind": "profile"},
		}),
	)
}
