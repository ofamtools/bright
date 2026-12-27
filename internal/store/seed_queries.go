package store

import (
	"context"

	"bright/internal/domain"
)

const (
	// DataQueryBarSetting toggles the Query Builder filter & sort bar on the Data page.
	DataQueryBarSetting = "ui.data_query_bar"
	// TableAutoExpandColSetting auto-expands the focused column in Data & Config tables
	// when content is truncated and horizontal room is available.
	TableAutoExpandColSetting = "ui.table_auto_expand_col"
	// ConfigCellFocusSetting defaults Config tables (Profiles, Settings, Modes, etc.)
	// to cell-level focus with expandable columns and direct cell editing.
	ConfigCellFocusSetting = "ui.config_cell_focus"
)

// queryNoun defines the first-class `query` noun for saved SQLite JSON property queries.
func queryNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "query",
		LabelProp:   "title",
		Plural:      "Queries",
		Icon:        "⌕",
		Color:       "cyan",
		Description: "Saved reusable queries with JSON property filters, AND/OR matching, and sort order for DB Explorer, CLI, and MCP.",
		MinorMode:   "minor.query",
		Columns:     []string{"title", "targetKind", "match", "sortBy", "sortDir"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "targetKind", Label: "Noun", Type: domain.PropRef, TargetKind: "noun"},
			{Name: "match", Label: "Match", Type: domain.PropEnum, Options: []string{"and", "or"}, Default: "and"},
			{Name: "conditions", Label: "Filters", Type: domain.PropJSON},
			{Name: "sortBy", Label: "Sort By", Type: domain.PropString},
			{Name: "sortDir", Label: "Sort Order", Type: domain.PropEnum, Options: []string{"asc", "desc"}, Default: "asc"},
			{Name: "search", Label: "Search Text", Type: domain.PropString},
			{Name: "tag", Label: "Tag", Type: domain.PropString},
			{Name: "includeArchived", Label: "Include Archived", Type: domain.PropBool, Default: false},
			{Name: "limit", Label: "Limit", Type: domain.PropInt},
			{Name: "description", Type: domain.PropText},
		},
	}
}

func querySettings() map[string]map[string]any {
	return map[string]map[string]any{
		DataQueryBarSetting: {
			"title":       "Show Query Builder Bar on Data Explorer",
			"value":       true,
			"valueType":   "bool",
			"category":    "data",
			"description": "Display the interactive JSON-property filter and sort bar on the Data Explorer page (q query menu with save and clear, F add filter, Q saved queries).",
		},
		TableAutoExpandColSetting: {
			"title":       "Auto-Expand Focused Table Column",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Automatically expand the focused column in Data Explorer and Config tables to fit its content when values would otherwise truncate (E locks/unlocks expansion, +/- resizes).",
		},
		ConfigCellFocusSetting: {
			"title":       "Cell-First Focus on Config Tables",
			"value":       true,
			"valueType":   "bool",
			"category":    "config",
			"description": "Default Config tables (Profiles, Settings, Modes, Bindings, etc.) to cell-level focus with expandable columns and direct cell editing (press m to cycle cell/row/column, < / > between cells).",
		},
	}
}

func seedQueryDefaults(ctx context.Context, s *Store) error {
	return ensure(ctx, s, "mode", "minor.query", map[string]map[string]any{
		"minor.query": {
			"title":       "Query Minor Mode",
			"kind":        "minor",
			"targetKind":  "query",
			"enabled":     true,
			"description": "Saved query actions: open in Data Explorer, run query, inspect conditions.",
		},
	}["minor.query"])
}
