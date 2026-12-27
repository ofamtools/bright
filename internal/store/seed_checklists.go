package store

import (
	"context"

	"bright/internal/domain"
)

// SettingChecklistsSplit controls whether the Checklists page renders the checklists
// selector sidebar beside the active checklist's items outliner.
const SettingChecklistsSplit = "ui.checklists_split"

func checklistSettings() map[string]map[string]any {
	return map[string]map[string]any{
		SettingChecklistsSplit: {
			"title":       "Checklists Split Sidebar",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Show checklist selector beside items on the Checklists page.",
		},
		"ui.checklists_tree_folding": {
			"title":       "Checklists Tree Folding",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Enable collapsing and expanding nested checklist item subtrees (z a/c/o/M/R).",
		},
		"ui.checklists_done_bottom": {
			"title":       "Checklists Completed Section at Bottom",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Group fully completed root checklist trees into a separated Done section at the bottom.",
		},
		"ui.checklists_root_spacing": {
			"title":       "Checklists Root Group Spacing",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Add a blank breathing row above non-first root items on the Checklists tree.",
		},
		"ui.checklists_sticky_ancestors": {
			"title":       "Checklists Sticky Ancestor Headers",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Pin scrolled-off ancestor checklist items at the top of the viewport.",
		},
		"ui.checklists_gutter_styling": {
			"title":       "Checklists Left-Gutter Status Bar",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show a semantic left-gutter state bar on unfocused checklist items.",
		},
		"ui.checklists_keep_spacers": {
			"title":       "Keep Checklists Blank Spacers",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Keep blank spacer rows created with Enter in the Checklists tree while trimming trailing blank rows on Escape.",
		},
	}
}

func checklistNouns() []domain.NounSchema {
	return []domain.NounSchema{
		{
			Kind:        "checklist",
			LabelProp:   "title",
			Plural:      "Checklists",
			Icon:        "☑",
			Color:       "emerald",
			Description: "Custom named (or unnamed) editable checklists with per-list custom item states.",
			MinorMode:   "minor.checklist",
			Columns:     []string{"title", "states", "projectId", "taskId", "starred"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString, Description: "Optional checklist name (blank displays as Untitled checklist)"},
				{Name: "states", Type: domain.PropJSON, Default: []string{"open", "done"}, Description: "Ordered list of custom state names defined per checklist"},
				{Name: "description", Type: domain.PropText},
				{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
				{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
				{Name: "starred", Type: domain.PropBool, Default: false},
				{Name: "tags", Type: domain.PropTags},
				{Name: "order", Type: domain.PropInt, Default: 0},
			},
		},
		{
			Kind:        "checklist_item",
			LabelProp:   "title",
			Plural:      "Checklist Items",
			Icon:        "☐",
			Color:       "cyan",
			Description: "Hierarchical editable items inside a checklist, cycling through that checklist's custom states.",
			MinorMode:   "minor.checklist_item",
			ParentProp:  "parentId",
			Columns:     []string{"title", "state", "checklistId", "level", "starred"},
			Properties: []domain.PropertySpec{
				{Name: "title", Type: domain.PropString},
				{Name: "body", Type: domain.PropText},
				{Name: "checklistId", Type: domain.PropRef, TargetKind: "checklist"},
				{Name: "parentId", Type: domain.PropRef, TargetKind: "checklist_item"},
				{Name: "level", Type: domain.PropInt, Default: 1},
				{Name: "order", Type: domain.PropInt, Default: 0},
				{Name: "state", Type: domain.PropString, Default: "open"},
				{Name: "starred", Type: domain.PropBool, Default: false},
				{Name: "tags", Type: domain.PropTags},
			},
		},
	}
}

func checklistMinorModes() map[string]map[string]any {
	return map[string]map[string]any{
		"minor.checklist": {
			"title":       "Checklist Mode",
			"targetKind":  "checklist",
			"enabled":     true,
			"priority":    60,
			"description": "Contextual controls for custom checklists: rename, customize per-list states, and manage items.",
		},
		"minor.checklist_item": {
			"title":       "Checklist Item Mode",
			"targetKind":  "checklist_item",
			"enabled":     true,
			"priority":    60,
			"description": "Contextual controls for checklist items: cycle or pick custom states, indent/outdent, and edit inline.",
		},
	}
}

func seedChecklists(ctx context.Context, s *Store) error {
	for _, n := range checklistNouns() {
		if err := ensure(ctx, s, "noun", n.Kind, map[string]any{
			"title":       n.Plural,
			"labelProp":   n.EffectiveLabelProp(),
			"plural":      n.Plural,
			"icon":        n.Icon,
			"color":       n.Color,
			"description": n.Description,
			"minorMode":   n.MinorMode,
			"parentProp":  n.ParentProp,
			"columns":     n.Columns,
			"properties":  n.Properties,
		}); err != nil {
			return err
		}
	}
	for id, props := range checklistMinorModes() {
		if err := ensure(ctx, s, "mode", id, props); err != nil {
			return err
		}
	}
	return nil
}
