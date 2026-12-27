package catalog

// queryActions defines first-class catalog actions for the SQLite JSON Query Builder
// (running ad-hoc or saved queries across any noun's JSON properties, saving reusable
// queries, listing saved queries, and opening a saved query in the Data Explorer).
func queryActions() []ActionSpec {
	queryRef := ParamSpec{Name: "id", Type: "ref", TargetKind: "query", Description: "Saved query record"}
	nounRef := ParamSpec{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Noun kind to query"}
	targetNounRef := ParamSpec{Name: "targetKind", Type: "ref", TargetKind: "noun", Required: true, Description: "Noun kind the saved query targets"}
	targetNounOpt := ParamSpec{Name: "targetKind", Type: "ref", TargetKind: "noun", Description: "Optional noun kind filter"}

	return []ActionSpec{
		{
			ID: "query.run", Noun: "query", Verb: "run", Tier: "mid", Mode: "minor.query",
			DefaultKey: "r", ShortLabel: "run query",
			Title:       "Run JSON property query",
			Description: "Query Bright records by any core column or SQLite JSON property using operators (=, !=, contains, >, <, exists, empty, in), AND/OR matching, and sorting. Accepts either a saved query or ad-hoc parameters.",
			Params: []ParamSpec{
				queryRef,
				nounRef,
				{Name: "field", Type: "string", Description: "Single condition property name (shorthand for one condition)"},
				{Name: "op", Type: "string", Enum: []string{"=", "!=", "contains", ">", "<", "exists", "empty", "in"}, Default: "=", Description: "Single condition operator"},
				{Name: "value", Type: "string", Description: "Single condition comparison value (comma-separated for 'in')"},
				{Name: "conditions", Type: "json", Description: "List of filter conditions [{field, op, value}]"},
				{Name: "match", Type: "string", Enum: []string{"and", "or"}, Default: "and", Description: "Combine multiple conditions with AND (all) or OR (any)"},
				{Name: "sortBy", Type: "string", Description: "Property name to sort results by"},
				{Name: "desc", Type: "bool", Default: false, Description: "Sort descending when true"},
				{Name: "search", Type: "string", Description: "Optional text search narrowed after JSON filters"},
				{Name: "tag", Type: "string", Description: "Optional tag filter"},
				{Name: "limit", Type: "int", Description: "Maximum records to return"},
				{Name: "includeArchived", Type: "bool", Default: false, Description: "Include archived records"},
			},
		},
		{
			ID: "query.save", Noun: "query", Verb: "save", Tier: "atomic", Mode: "normal",
			Title:       "Save reusable query",
			Description: "Save a named query record with JSON property filter conditions, match combinator, and sort order so it can be re-run in Data Explorer, CLI, or MCP.",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true, Description: "Human-readable name for the saved query"},
				targetNounRef,
				{Name: "field", Type: "string", Description: "Optional single condition property name"},
				{Name: "op", Type: "string", Enum: []string{"=", "!=", "contains", ">", "<", "exists", "empty", "in"}, Default: "=", Description: "Optional single condition operator"},
				{Name: "value", Type: "string", Description: "Optional single condition value"},
				{Name: "conditions", Type: "json", Description: "List of filter conditions [{field, op, value}]"},
				{Name: "match", Type: "string", Enum: []string{"and", "or"}, Default: "and", Description: "Combine conditions with AND or OR"},
				{Name: "sortBy", Type: "string", Description: "Property name to sort by"},
				{Name: "sortDir", Type: "string", Enum: []string{"asc", "desc"}, Default: "asc", Description: "Sort direction"},
				{Name: "search", Type: "string", Description: "Optional search text"},
				{Name: "tag", Type: "string", Description: "Optional tag filter"},
				{Name: "limit", Type: "int", Description: "Optional result limit"},
				{Name: "includeArchived", Type: "bool", Default: false, Description: "Include archived records"},
				{Name: "description", Type: "string", Description: "Optional description of what this query answers"},
			},
		},
		{
			ID: "query.list", Noun: "query", Verb: "list", Tier: "atomic", Mode: "normal",
			Title:       "List saved queries",
			Description: "List saved reusable JSON property queries, optionally filtered by target noun.",
			Params:      []ParamSpec{targetNounOpt},
		},
		{
			ID: "query.open", Noun: "query", Verb: "open", Tier: "atomic", Mode: "minor.query",
			DefaultKey: "o", ShortLabel: "open in explorer",
			Title:       "Open query in Data Explorer",
			Description: "Load a saved query into the Data Explorer with its target noun, filters, and sort order applied.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "query", Required: true, Description: "Saved query record to open"},
			},
		},
	}
}
