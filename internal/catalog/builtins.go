package catalog

// BuiltinActions declares the complete data-driven action catalog.
// Every action listed here automatically appears in:
//  1. Keybindings (Vim major + Emacs minor modes)
//  2. Command Palette (':' / ';')
//  3. Contextual Help ('?') & Inspector Top Actions
//  4. CLI subcommands ('bright <noun> <verb>')
//  5. MCP Server Tools ('bright mcp serve')
func BuiltinActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.motion", Noun: "ui", Verb: "motion", Tier: "atomic", Mode: "normal",
			Title: "Move selection", ShortLabel: "move", Description: "Move by a relative distance or jump to a position.",
			Params: []ParamSpec{
				{Name: "unit", Type: "string", Required: true, Enum: []string{"row", "item", "column", "first", "last", "start", "end", "half", "screen", "viewport_top", "viewport_mid", "viewport_bottom", "group", "root"}},
				{Name: "delta", Type: "int", Default: 1},
				{Name: "count", Type: "int", Default: 1},
				{Name: "hasCount", Type: "bool", Default: false},
				{Name: "firstNonBlank", Type: "bool", Default: false},
				{Name: "wrap", Type: "bool", Default: false},
			},
		},
		{
			ID: "ui.readline", Noun: "ui", Verb: "readline", Tier: "atomic", Mode: "insert",
			Title: "Readline text edit", ShortLabel: "readline", Description: "Apply an editing operation to the active input.",
			Params: []ParamSpec{
				{Name: "operation", Type: "string", Required: true, Enum: []string{"start", "end", "left", "right", "word-left", "word-right", "backspace", "delete", "kill-word", "kill-next", "kill-start", "kill-end", "yank", "transpose", "undo", "previous", "next", "newline"}},
			},
		},
		// --- Universal Atomic Record & Schema Actions ---
		{
			ID: "record.list", Noun: "record", Verb: "list",
			Title: "List records", Description: "Query records of any noun kind with optional search and filters.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Noun kind (task, pane, pr, slack_message, video, link, or custom)"},
				{Name: "search", Type: "string", Description: "Case-insensitive substring filter"},
				{Name: "tag", Type: "string", Description: "Filter to records carrying this tag name"},
				{Name: "includeArchived", Type: "bool", Default: false, Description: "Include archived records"},
				{Name: "limit", Type: "int", Description: "Maximum rows to return"},
			},
		},
		{
			ID: "dot.list", Noun: "dot", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List linked dots", Description: "Resolve linked records in display order.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "dot.next", Noun: "dot", Verb: "next", Tier: "atomic", Mode: "normal",
			Title: "Focus next dot", Description: "Move forward through linked records.",
			DefaultKey: ".", ShortLabel: "focus next dot",
		},
		{
			ID: "dot.prev", Noun: "dot", Verb: "prev", Tier: "atomic", Mode: "normal",
			Title: "Focus previous dot", Description: "Move backward through linked records.",
			DefaultKey: ",", ShortLabel: "focus previous dot",
		},
		{
			ID: "dot.open", Noun: "dot", Verb: "open", Tier: "atomic", Mode: "normal",
			Title: "Open dot", Description: "Open the focused dot or a specified record.",
			DefaultKey: "g d", ShortLabel: "open dot",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: false},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: false},
			},
		},
		{
			ID: "dot.clear", Noun: "dot", Verb: "clear", Tier: "atomic", Mode: "normal",
			Title: "Clear dot focus", Description: "Return focus to the parent record.",
			When: "dotFocused",
		},
		{
			ID: "dot.cycle_style", Noun: "dot", Verb: "cycle_style", Tier: "atomic", Mode: "normal",
			Title: "Cycle dot style", Description: "Switch between blocks, labels and off.",
			DefaultKey: "g D", ShortLabel: "cycle dot style",
			Params: []ParamSpec{{Name: "style", Type: "string", Enum: []string{"blocks", "labels", "off"}}},
		},
		{
			ID: "record.show", Noun: "record", Verb: "show",
			Title: "Open record Show page", Description: "Open a Focus-style page for any record with live editable properties and dynamic relation sections.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g o", ShortLabel: "show page",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.graph", Noun: "record", Verb: "graph",
			Title: "Inspect connected record graph", Description: "Return 1-hop direct and 2-hop indirect connected records across all relations for any record.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "depth", Type: "int", Default: 2},
			},
		},
		{
			ID: "record.create", Noun: "record", Verb: "create",
			Title: "Create record", Description: "Create a record of any noun kind (even brand new kinds without migrations).",
			Tier: "atomic", Mode: "normal", DefaultKey: "n", ShortLabel: "new",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", TargetKind: "noun", AllowNew: true, Required: true},
				{Name: "id", Type: "string", Description: "Optional explicit ID"},
				{Name: "title", Type: "string", Description: "Primary title"},
				{Name: "props", Type: "json", Description: "Additional arbitrary JSON properties"},
			},
		},
		{
			ID: "record.set", Noun: "record", Verb: "set",
			Title: "Set property", Description: "Edit or add any property on any record on the fly.",
			Tier: "atomic", Mode: "normal", DefaultKey: "e", ShortLabel: "edit",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "key", Type: "string", Required: true},
				{Name: "value", Type: "string", Required: true},
			},
		},
		{
			ID: "record.toggle_star", Noun: "record", Verb: "toggle_star",
			Title: "Toggle star", Description: "Star or unstar any focused record consistently across all pages and nouns.",
			Tier: "atomic", Mode: "normal", DefaultKey: "*", ShortLabel: "star",
			When: "hasFocus",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.toggle_pin", Noun: "record", Verb: "toggle_pin",
			Title: "Toggle pin", Description: "Pin or unpin any focused record. Pinned artifacts and threads stay above the pages of a task's hub.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g *", ShortLabel: "pin",
			When: "hasFocus",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.delete", Noun: "record", Verb: "delete",
			Title: "Archive / delete record", Description: "Archive a record (preserving all properties and relations; undoable with u). Pass permanent=true to permanently delete.",
			Tier: "atomic", Mode: "normal", DefaultKey: "d", ShortLabel: "archive", Destructive: true,
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "permanent", Type: "bool", Default: false, Description: "Permanently delete instead of archiving"},
			},
		},
		{
			ID: "record.restore", Noun: "record", Verb: "restore",
			Title: "Restore archived record", Description: "Unarchive an archived record so it reappears in active views.",
			Tier: "atomic", Mode: "normal", ShortLabel: "restore",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.duplicate", Noun: "record", Verb: "duplicate",
			Title: "Duplicate record", Description: "Clone a record with all its properties under a new ID.",
			Tier: "mid", Mode: "normal", ShortLabel: "duplicate",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.copy", Noun: "record", Verb: "copy",
			Title: "Copy (yank) record", Description: "Copy the focused record to the yank register and system clipboard.",
			Tier: "atomic", Mode: "normal", DefaultKey: "y y", ShortLabel: "copy",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.paste", Noun: "record", Verb: "paste",
			Title: "Paste copied record or text", Description: "Paste the last yanked record below the cursor (or paste text into the Feed composer).",
			Tier: "atomic", Mode: "normal", DefaultKey: "p", ShortLabel: "paste",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind"},
				{Name: "afterId", Type: "ref", TargetKind: "task", Description: "Optional task ID to insert the pasted task directly after"},
				{Name: "text", Type: "string", Description: "Optional text to paste as a new task"},
			},
		},
		{
			ID: "record.undo", Noun: "record", Verb: "undo",
			Title: "Undo last change", Description: "Revert the most recent record mutation using the event ledger.",
			Tier: "atomic", Mode: "normal", DefaultKey: "u", ShortLabel: "undo",
		},
		{
			ID: "relation.add", Noun: "relation", Verb: "add",
			Title: "Relate records", Description: "Create a directed typed edge connecting any two records.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g r", ShortLabel: "relate",
			Params: []ParamSpec{
				{Name: "fromKind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "fromId", Type: "ref", TargetKindFrom: "fromKind", Required: true},
				{Name: "edge", Type: "string", Required: true},
				{Name: "toKind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "toId", Type: "ref", TargetKindFrom: "toKind", Required: true},
			},
		},
		{
			ID: "relation.remove", Noun: "relation", Verb: "remove",
			Title: "Unrelate records", Description: "Remove a directed typed edge between two records.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "fromKind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "fromId", Type: "ref", TargetKindFrom: "fromKind", Required: true},
				{Name: "edge", Type: "string", Required: true},
				{Name: "toKind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "toId", Type: "ref", TargetKindFrom: "toKind", Required: true},
			},
		},
		{
			ID: "relation.list", Noun: "relation", Verb: "list",
			Title: "List relations", Description: "List all incoming and outgoing edges for a record.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "edge", Type: "string"},
			},
		},
		{
			ID: "noun.define", Noun: "noun", Verb: "define",
			Title: "Define new noun", Description: "Register a brand new entity type on the fly with zero migrations.",
			Tier: "mid", Mode: "normal", DefaultKey: "g N", ShortLabel: "new noun",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Required: true},
				{Name: "plural", Type: "string"},
				{Name: "labelProp", Type: "string", Default: "title"},
				{Name: "icon", Type: "string", Default: "◆"},
				{Name: "color", Type: "string", Default: "cyan", Enum: []string{"amber", "blue", "cyan", "emerald", "magenta", "pink", "rose", "violet"}},
				{Name: "minorMode", Type: "string"},
				{Name: "description", Type: "string"},
			},
		},
		{
			ID: "noun.list", Noun: "noun", Verb: "list",
			Title: "List noun schemas", Description: "List all built-in and user-defined noun schemas.",
			Tier: "atomic", Mode: "normal",
		},

		// --- Task Management & Agent Wiring (minor.task) ---
		{
			ID: "task.list", Noun: "task", Verb: "list",
			Title: "List tasks", Description: "List hierarchical tasks with optional status filter.",
			Tier: "atomic", Mode: "minor.task",
			Params: []ParamSpec{
				{Name: "status", Type: "string", Enum: []string{"todo", "in_progress", "review", "blocked", "done"}},
				{Name: "tag", Type: "string", Description: "Filter to tasks carrying this tag"},
				{Name: "includeArchived", Type: "bool", Default: false, Description: "Include archived tasks"},
			},
		},
		{
			ID: "task.create", Noun: "task", Verb: "create",
			Title: "Create task", Description: "Create a new root or child task.",
			Tier: "atomic", Mode: "minor.task",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true},
				{Name: "body", Type: "string", Description: "Full original words. When title is short or a summary, put the owner's exact words here"},
				{Name: "parentId", Type: "ref", TargetKind: "task"},
				{Name: "priority", Type: "string", Enum: []string{"p0", "p1", "p2", "p3"}, Default: "p1"},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "cwd", Type: "string"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
			},
		},
		{
			ID: "task.tree", Noun: "task", Verb: "tree",
			Title: "Inspect task & subtasks", Description: "Return a task and all its recursive subtasks in tree order.",
			Tier: "atomic", Mode: "minor.task",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "task", Required: true}},
		},
		{
			ID: "task.add_subtask", Noun: "task", Verb: "add_subtask",
			Title: "Add child subtask", Description: "Create a child subtask under the focused task.",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "c", ShortLabel: "subtask",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "title", Type: "string"},
				{Name: "body", Type: "string", Description: "Full original words. When title is short or a summary, put the owner's exact words here"},
			},
		},
		{
			ID: "task.indent", Noun: "task", Verb: "indent",
			Title: "Indent into subtask", Description: "Nest focused task as a subtask of the task above it.",
			Tier: "atomic", Mode: "minor.task", DefaultKey: ">", ShortLabel: "indent",
			When:   "focusedKind==task",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "task", Required: true}},
		},
		{
			ID: "task.outdent", Noun: "task", Verb: "outdent",
			Title: "Outdent subtask", Description: "Promote a subtask up one hierarchy level.",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "<", ShortLabel: "outdent",
			When:   "focusedKind==task",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "task", Required: true}},
		},
		{
			ID: "task.fold", Noun: "task", Verb: "fold",
			Title: "Fold or unfold task tree", Description: "Collapse or expand a task's subtask tree (toggle, collapse, expand, collapse_all, expand_all).",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "space", ShortLabel: "fold/unfold",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task"},
				{Name: "state", Type: "string", Enum: []string{"toggle", "collapse", "expand", "collapse_all", "expand_all"}, Default: "toggle"},
			},
		},
		{
			ID: "task.mark_today", Noun: "task", Verb: "mark_today",
			Title: "Toggle task for Today", Description: "Toggle today's date on the task (adds or removes today from todayHistory while preserving past days).",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "t", ShortLabel: "today",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "temporary", Type: "bool", Default: false},
			},
		},
		{
			ID: "task.rollover_today", Noun: "task", Verb: "rollover_today",
			Title: "Roll over past Today task", Description: "Promote a copy (or link) of an unfinished task from a past day into Today while preserving history.",
			Tier: "mid", Mode: "minor.task", DefaultKey: "R", ShortLabel: "rollover",
			When:   "focusedKind==task",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "task", Required: true}},
		},
		{
			ID: "task.cycle_status", Noun: "task", Verb: "cycle_status",
			Title: "Cycle task status", Description: "Advance task status (todo -> in_progress -> review -> done).",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "s", ShortLabel: "cycle status",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
			},
		},
		{
			ID: "task.pick_status", Noun: "task", Verb: "pick_status",
			Title: "Pick task status", Description: "Open fuzzy picker to set task status directly (todo, in_progress, review, blocked, done).",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "S", ShortLabel: "pick status",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "status", Type: "string", Enum: []string{"todo", "in_progress", "review", "blocked", "done"}},
			},
		},
		{
			ID: "task.pick_priority", Noun: "task", Verb: "pick_priority",
			Title: "Pick task priority", Description: "Open fuzzy picker to set task priority directly (p0, p1, p2, p3).",
			Tier: "atomic", Mode: "minor.task", DefaultKey: "P", ShortLabel: "pick priority",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "priority", Type: "string", Enum: []string{"p0", "p1", "p2", "p3"}},
			},
		},
		{
			ID: "task.complete", Noun: "task", Verb: "complete",
			Title: "Complete task tree", Description: "Mark a task (and by default its entire descendant subtask tree) done.",
			Tier: "mid", Mode: "minor.task",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "cascadeSubtasks", Type: "bool", Default: true},
			},
		},
		{
			ID: "task.send_prompt", Noun: "task", Verb: "send_prompt",
			Title: "Send task prompt", Description: "Send text to a chosen pane, a live agent in the task tree, or a new agent.",
			Tier: "atomic", Mode: "minor.task", ShortLabel: "send prompt", When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "text", Type: "string", Required: true},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "spawnNew", Type: "bool", Default: false},
			},
		},
		{
			ID: "task.hub_compose", Noun: "task", Verb: "hub_compose",
			Title: "Compose a prompt for the selected task", Description: "Compose a prompt for the selected task.",
			Tier: "atomic", Mode: "normal", DefaultKey: "m", ShortLabel: "message agent", When: "page==tasks",
		},
		{
			ID: "task.hub_pick_target", Noun: "task", Verb: "hub_pick_target",
			Title: "Choose a target pane for task prompts", Description: "Choose a target pane for task prompts.",
			Tier: "atomic", Mode: "normal", DefaultKey: "W", ShortLabel: "target pane", When: "page==tasks",
			Params: []ParamSpec{{Name: "paneId", Type: "ref", TargetKind: "pane"}},
		},
		{
			ID: "task.hub_cycle_view", Noun: "task", Verb: "hub_cycle_view",
			Title: "Switch the task work view", Description: "Switch the task work view (built-in views plus any custom tag-based scope views).",
			Tier: "atomic", Mode: "normal", DefaultKey: "alt+v", ShortLabel: "work view", When: "page==tasks",
			Params: []ParamSpec{{Name: "view", Type: "string", Description: "Built-in view (all, active, needs_you, done) or custom tag view scope ID/title"}},
		},
		{
			ID: "task.hub_cycle_lane_scope", Noun: "task", Verb: "hub_cycle_lane_scope",
			Title: "Cycle lane parent grouping view", Description: "Toggle or set Tasks > Lanes dual-parent grouping between wave, feature, both, and tree (v on Lanes tab).",
			Tier: "atomic", Mode: "normal", ShortLabel: "lane grouping", When: "page==tasks",
			Params: []ParamSpec{{Name: "mode", Type: "string", Enum: []string{"auto", "wave", "feature", "both", "tree"}}},
		},
		{
			ID: "task.hub_cycle_tag", Noun: "task", Verb: "hub_cycle_tag",
			Title: "Cycle lane tag filter", Description: "Cycle or set the active feature/wave tag filter on Tasks > Lanes (t on Lanes tab).",
			Tier: "atomic", Mode: "normal", ShortLabel: "lane tag filter", When: "page==tasks",
			Params: []ParamSpec{{Name: "tag", Type: "string", Description: "Tag name, wave:<slug>, all, next, or prev"}},
		},
		{
			ID: "task.hub_custom_view", Noun: "task", Verb: "hub_custom_view",
			Title: "Pick or manage custom tag views", Description: "Open a fuzzy picker of custom tag-based scope views on Tasks or switch directly to one.",
			Tier: "mid", Mode: "normal", ShortLabel: "custom tag view", When: "page==tasks",
			Params: []ParamSpec{{Name: "view", Type: "string", Description: "Optional scope ID or title to select directly"}},
		},
		{
			ID: "task.hub_create_tag_view", Noun: "task", Verb: "hub_create_tag_view",
			Title: "Create custom multi-tag view", Description: "Create a custom multi-tag scope view on Tasks (ANY-match by default, optional tagMatch=all) via multi-select tag picker or explicit tags.",
			Tier: "mid", Mode: "normal", ShortLabel: "new tag view", When: "page==tasks",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Description: "Optional view title (defaults to #tag1 + #tag2)"},
				{Name: "tags", Type: "string", Description: "Comma-separated tag names (omit in TUI to open multi-select tag picker)"},
				{Name: "tagMatch", Type: "string", Enum: []string{"any", "all"}, Default: "any", Description: "Tag matching semantics: any (OR, default) or all (AND)"},
			},
		},
		{
			ID: "task.hub_cycle_tab", Noun: "task", Verb: "hub_cycle_tab",
			Title: "Switch the task hub tab", Description: "Switch the task hub tab.",
			Tier: "atomic", Mode: "normal", DefaultKey: "alt+t", ShortLabel: "hub tab", When: "page==tasks",
			Params: []ParamSpec{{Name: "tab", Type: "string", Enum: []string{"overview", "lanes", "panes", "artifacts", "thread"}}},
		},
		{
			ID: "task.hub_filter_threads", Noun: "task", Verb: "hub_filter_threads",
			Title: "Filter a task's threads by pane", Description: "Choose which panes the task's Thread tab lists threads from, or all of them (f on the Thread tab).",
			Tier: "mid", Mode: "normal", ShortLabel: "thread panes", When: "page==tasks",
			Params: []ParamSpec{{Name: "panes", Type: "string", Description: "Comma-separated pane IDs, or all"}},
		},
		{
			ID: "task.hub_filter_artifacts", Noun: "task", Verb: "hub_filter_artifacts",
			Title: "Show one type of a task's artifacts", Description: "Narrow the task's Artifacts tab to questions, documents or another type (f and F on the Artifacts tab).",
			Tier: "atomic", Mode: "normal", ShortLabel: "artifact type", When: "page==tasks",
			Params: []ParamSpec{{Name: "type", Type: "string", Description: "A noun such as question, or all, next or prev"}},
		},
		{
			ID: "task.hub_page", Noun: "task", Verb: "hub_page",
			Title: "Go to a page of artifacts or threads", Description: "Turn the page of the task's Artifacts or Thread tab (< and >, or = to type a page number).",
			Tier: "atomic", Mode: "normal", ShortLabel: "go to page", When: "page==tasks",
			Params: []ParamSpec{{Name: "to", Type: "string", Description: "next, prev or a page number"}},
		},
		{
			ID: "task.hub_toggle_split", Noun: "task", Verb: "hub_toggle_split",
			Title: "Toggle the task hub split", Description: "Toggle the task hub split.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g H", ShortLabel: "toggle hub", When: "page==tasks",
		},
		{
			ID: "task.hub_toggle_dock", Noun: "task", Verb: "hub_toggle_dock",
			Title: "Toggle the Active Panes dock", Description: "Show or hide the Active Panes dock at the bottom of the Tasks page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g h d", ShortLabel: "toggle dock", When: "page==tasks",
		},
		{
			ID: "task.assign", Noun: "task", Verb: "assign",
			Title: "Assign to task", Description: "Assign any record (pane, doc, link, PR, page, command, service, snippet, context, custom noun, etc.) to one or more tasks (many-to-many).",
			Tier: "mid", Mode: "normal", DefaultKey: "g K", ShortLabel: "assign task",
			When: "hasFocus",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "tasks", Type: "string", Description: "Comma-separated task titles or IDs (or array in MCP) to sync"},
				{Name: "items", Type: "string", Description: "When kind=task, comma-separated kind:id refs (or array in MCP) to sync onto this task"},
				{Name: "add", Type: "ref", TargetKind: "task", Description: "Optional single task to attach without removing existing tasks"},
				{Name: "remove", Type: "ref", TargetKind: "task", Description: "Optional single task to detach"},
			},
		},
		{
			ID: "task.dispatch_agent", Noun: "task", Verb: "dispatch_agent",
			Title: "Dispatch agent to task", Description: "Spawn a live CLI agent pane (claude/codex/antigravity/omp), link it to the task, and send the prompt.",
			Tier: "high", Mode: "minor.task", DefaultKey: "a", ShortLabel: "dispatch agent",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "prompt", Type: "string"},
				{Name: "cwd", Type: "string"},
			},
		},
		{
			ID: "task.run_pipeline", Noun: "task", Verb: "run_pipeline",
			Title: "Run pipeline on task", Description: "Pick and run any reusable deterministic + AI pipeline against this task.",
			Tier: "high", Mode: "minor.task", DefaultKey: "r", ShortLabel: "run pipeline",
			When: "focusedKind==task",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Required: true},
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline"},
			},
		},

		// --- Multiplexer & Agent Pane Actions (minor.pane) ---
		{
			ID: "pane.list", Noun: "pane", Verb: "list",
			Title: "List agent panes", Description: "List all active and historical multiplexed agent panes.",
			Tier: "atomic", Mode: "minor.pane",
		},
		{
			ID: "pane.spawn", Noun: "pane", Verb: "spawn",
			Title: "Spawn agent pane", Description: "Launch a real PTY session for claude, codex, antigravity, omp, or shell.",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "s", ShortLabel: "spawn pane",
			Params: []ParamSpec{
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "title", Type: "string"},
				{Name: "command", Type: "string", Description: "Optional explicit command override"},
				{Name: "cwd", Type: "string"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
				{Name: "parentId", Type: "ref", TargetKind: "pane"},
				{Name: "prompt", Type: "string"},
			},
		},
		{
			ID: "pane.run_shell", Noun: "pane", Verb: "run_shell",
			Title: "Run shell command", Description: "Prompt for a CLI command (or run directly) in a new interactive shell pane.",
			Tier: "mid", Mode: "normal", DefaultKey: "!", ShortLabel: "run shell cmd",
			Params: []ParamSpec{
				{Name: "command", Type: "string", Description: "CLI command to run in a new interactive shell pane"},
				{Name: "title", Type: "string"},
				{Name: "cwd", Type: "string"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
				{Name: "parentId", Type: "ref", TargetKind: "pane"},
			},
		},
		{
			ID: "pane.send", Noun: "pane", Verb: "send",
			Title: "Send prompt to pane", Description: "Write text + enter to a running multiplexed PTY session and record a Feed turn.",
			Tier: "mid", Mode: "minor.pane", DefaultKey: "r", ShortLabel: "prompt pane",
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane", Required: true},
				{Name: "text", Type: "string", Required: true},
				{Name: "submit", Type: "bool", Default: true},
			},
		},
		{
			ID: "pane.snapshot", Noun: "pane", Verb: "snapshot",
			Title: "Snapshot pane screen", Description: "Capture current visible VT100 terminal text from a live pane.",
			Tier: "atomic", Mode: "minor.pane",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane", Required: true},
			},
		},
		{
			ID: "pane.attach", Noun: "pane", Verb: "attach",
			Title: "Attach live terminal", Description: "Enter live PTY keyboard passthrough mode (ctrl+a d to detach).",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "enter", ShortLabel: "attach",
			When: "focusedKind==pane && !dotFocused",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane"},
			},
		},
		{
			ID: "pane.stop", Noun: "pane", Verb: "stop",
			Title: "Stop pane", Description: "Gracefully terminate a running PTY process.",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "x", ShortLabel: "stop pane", Destructive: true,
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane", Required: true},
			},
		},
		{
			ID: "pane.assign_task", Noun: "pane", Verb: "assign_task",
			Title: "Assign pane to task", Description: "Link an agent pane to a task record.",
			Tier: "mid", Mode: "minor.pane", DefaultKey: "A", ShortLabel: "assign task",
			When: "focusedKind==pane",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane", Required: true},
				{Name: "taskId", Type: "ref", TargetKind: "task", Required: true},
			},
		},
		{
			ID: "pane.cycle_layout", Noun: "pane", Verb: "cycle_layout",
			Title: "Cycle mux layout", Description: "Switch simultaneous multi-agent screen layout (grid / columns / stack / focus).",
			Tier: "atomic", Mode: "normal", DefaultKey: "g L", ShortLabel: "layout",
		},
		{
			ID: "pane.pick_layout", Noun: "pane", Verb: "pick_layout",
			Title: "Pick mux layout", Description: "Open fuzzy picker to select a multi-agent screen layout directly (grid, columns, stack, focus).",
			Tier: "atomic", Mode: "normal", DefaultKey: "g l", ShortLabel: "pick layout",
			Params: []ParamSpec{
				{Name: "layout", Type: "string", Enum: []string{"grid", "columns", "stack", "focus"}},
			},
		},
		{
			ID: "pane.pick", Noun: "pane", Verb: "pick",
			Title: "Pick live agent pane", Description: "Open fuzzy picker to jump directly to any live multiplexed agent pane.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g a", ShortLabel: "pick pane",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane"},
			},
		},
		{
			ID: "pane.zoom", Noun: "pane", Verb: "zoom",
			Title: "Toggle pane zoom", Description: "Fullscreen the focused live terminal pane and snap back to tiled view (z in minor.pane, ctrl+a z in minor.pane.live).",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "z", ShortLabel: "zoom",
			When: "focusedKind==pane",
		},
		{
			ID: "pane.detach", Noun: "pane", Verb: "detach",
			Title: "Detach live PTY pane", Description: "Exit live PTY passthrough mode back to normal navigation without stopping the pane.",
			Tier: "atomic", Mode: "minor.pane.live", ShortLabel: "detach",
			When: "liveAttach",
		},
		{
			ID: "pane.copy_mode", Noun: "pane", Verb: "copy_mode",
			Title: "Enter terminal copy mode", Description: "Open tmux/Vim copy mode on the live or focused terminal pane (ctrl+a [) to scroll, search, select, and yank to clipboard.",
			Tier: "mid", Mode: "normal", DefaultKey: "ctrl+a [", ShortLabel: "copy mode",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pane", Description: "Pane ID (defaults to live or focused pane)"},
			},
		},
		{
			ID: "pane.cycle_view", Noun: "pane", Verb: "cycle_view",
			Title: "Cycle pane card view", Description: "Cycle collapsed card between Summary (1/2) and Turns (2/2), or expanded modal across Summary/Turns/PTY (3 views).",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "f", ShortLabel: "cycle view",
			When:   "focusedKind==pane",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pane"}},
		},
		{
			ID: "pane.toggle_expand", Noun: "pane", Verb: "toggle_expand",
			Title: "Expand / collapse pane modal", Description: "Expand the focused pane into a 70%x70% modal with Summary, Turns, and Liveable PTY views.",
			Tier: "atomic", Mode: "minor.pane", DefaultKey: "space", ShortLabel: "expand",
			When:   "focusedKind==pane",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pane"}},
		},
		{
			ID: "pane.switch_workspace", Noun: "pane", Verb: "switch_workspace",
			Title: "Switch pane workspace", Description: "Open fuzzy task workspace switcher on the Agents multiplexer page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "W", ShortLabel: "workspace",
			When: "page==agents",
		},
		{
			ID: "agent.event", Noun: "agent", Verb: "event",
			Title: "Report agent lifecycle event", Description: "Hook endpoint for CLI agents (claude/codex/agy/omp) to report exact done/needs_input/running transitions.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "pane", Type: "ref", TargetKind: "pane", AllowNew: true, Required: true},
				{Name: "state", Type: "string", Required: true, Enum: []string{"running", "idle", "needs_input", "done", "failed"}},
				{Name: "summary", Type: "string"},
			},
		},

		// --- Multi-Agent Feed Turn Actions (minor.turn) ---
		{
			ID: "turn.create", Noun: "turn", Verb: "create",
			Title: "Create feed turn", Description: "Record a prompt/response turn in the multi-agent feed.",
			Tier: "atomic", Mode: "minor.turn",
			Params: []ParamSpec{
				{Name: "prompt", Type: "string", Required: true},
				{Name: "harness", Type: "string"},
				{Name: "role", Type: "string", Default: "user"},
				{Name: "status", Type: "string", Default: "queued"},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
			},
		},
		{
			ID: "turn.reply", Noun: "turn", Verb: "reply",
			Title: "Reply to turn", Description: "Send a follow-up prompt to the turn's linked agent pane (spawning one if needed). Without text it opens the reply box below the thread.",
			Tier: "high", Mode: "minor.turn", DefaultKey: "r", ShortLabel: "reply",
			When: "focusedKind==turn",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "turn", Required: true},
				{Name: "text", Type: "string", Required: true},
			},
		},
		{
			ID: "turn.toggle_read", Noun: "turn", Verb: "toggle_read",
			Title: "Toggle read state", Description: "Mark a feed turn read or unread.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "U", ShortLabel: "toggle read",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn", Required: true}},
		},
		{
			ID: "turn.toggle_star", Noun: "turn", Verb: "toggle_star",
			Title: "Toggle star", Description: "Star or unstar a feed turn (universal binding is `*` via record.toggle_star).",
			Tier: "atomic", Mode: "minor.turn", ShortLabel: "star",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn", Required: true}},
		},
		{
			ID: "turn.cycle_view", Noun: "turn", Verb: "cycle_view",
			Title: "Cycle card view", Description: "Cycle collapsed card between Summary (1/2) and Conversation Turns (2/2) — expand (space) for 3-view modal with Liveable PTY.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "f", ShortLabel: "cycle view",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn"}},
		},
		{
			ID: "turn.summarize", Noun: "turn", Verb: "summarize",
			Title: "Summarize turn", Description: "Generate a concise deterministic summary of a feed turn.",
			Tier: "mid", Mode: "minor.turn", DefaultKey: "S", ShortLabel: "summarize",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn", Required: true}},
		},
		{
			ID: "turn.toggle_expand", Noun: "turn", Verb: "toggle_expand",
			Title: "Expand / collapse turn card", Description: "Expand the focused Feed card to show full live agent output and response.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "space", ShortLabel: "expand",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn"}},
		},
		{
			ID: "turn.open_pane", Noun: "turn", Verb: "open_pane",
			Title: "Open turn live pane", Description: "Jump to the Agents multiplexer focused on this turn's live PTY session.",
			Tier: "atomic", Mode: "minor.turn", DefaultKey: "v", ShortLabel: "open pane",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn"}},
		},
		{
			ID: "artifacts.browse", Noun: "artifacts", Verb: "browse",
			Title: "Browse & act on artifacts", Description: "Open fuzzy picker for all questions, PRs, docs, links, and code snippets linked to the focused task, turn, or pane.",
			Tier: "mid", Mode: "normal", DefaultKey: "V", ShortLabel: "artifacts",
		},
		// Feed composer pickers & multi-facet filter chords (all data-driven, zero clash with minor.turn!)
		{
			ID: "feed.pick_task", Noun: "feed", Verb: "pick_task",
			Title: "Pick task for prompt", Description: "Open fuzzy autocomplete task picker for the Feed composer.",
			Tier: "atomic", Mode: "normal", DefaultKey: "K", ShortLabel: "pick task",
			When: "page==feed && focusedKind==turn",
		},
		{
			ID: "feed.pick_target", Noun: "feed", Verb: "pick_target",
			Title: "Pick target pane", Description: "Open fuzzy autocomplete target pane picker for the Feed composer.",
			Tier: "atomic", Mode: "normal", DefaultKey: "t", ShortLabel: "pick target",
			When: "page==feed && focusedKind==turn",
		},
		{
			ID: "feed.pick_profile", Noun: "feed", Verb: "pick_profile",
			Title: "Pick model profile", Description: "Open fuzzy autocomplete model profile picker for the Feed composer.",
			Tier: "atomic", Mode: "normal", DefaultKey: "m", ShortLabel: "pick profile",
			When: "page==feed && focusedKind==turn",
		},
		{
			ID: "feed.expand_all", Noun: "feed", Verb: "expand_all",
			Title: "Expand / collapse all cards", Description: "Toggle expanding or collapsing all visible Feed cards.",
			Tier: "atomic", Mode: "normal", DefaultKey: "E", ShortLabel: "expand all",
			When: "page==feed",
		},
		{
			ID: "feed.toggle_signals", Noun: "feed", Verb: "toggle_signals",
			Title: "Toggle Signals & Q&A view", Description: "Switch Feed between Turn cards and captured Signals/Questions/Artifacts.",
			Tier: "atomic", Mode: "normal", DefaultKey: "Q", ShortLabel: "signals/Q&A",
			When: "page==feed",
		},
		{
			ID: "feed.filter_unread", Noun: "feed", Verb: "filter_unread",
			Title: "Filter Feed: Unread only", Description: "Toggle Unread-only filter chip on Feed.",
			Tier: "atomic", Mode: "normal", DefaultKey: "F u", ShortLabel: "filter unread",
			When: "page==feed",
		},
		{
			ID: "feed.filter_starred", Noun: "feed", Verb: "filter_starred",
			Title: "Filter Feed: Starred only", Description: "Toggle Starred-only filter chip on Feed.",
			Tier: "atomic", Mode: "normal", DefaultKey: "F s", ShortLabel: "filter starred",
			When: "page==feed",
		},
		{
			ID: "feed.filter_active", Noun: "feed", Verb: "filter_active",
			Title: "Filter Feed: Active/Working", Description: "Toggle Active/Working filter chip on Feed.",
			Tier: "atomic", Mode: "normal", DefaultKey: "F w", ShortLabel: "filter active",
			When: "page==feed",
		},
		{
			ID: "feed.filter_live", Noun: "feed", Verb: "filter_live",
			Title: "Filter Feed: Live panes only", Description: "Toggle Live-only filter chip on Feed to hide panes whose process exited or died.",
			Tier: "atomic", Mode: "normal", DefaultKey: "F l", ShortLabel: "filter live",
			When: "page==feed",
		},
		{
			ID: "feed.filter_task", Noun: "feed", Verb: "filter_task",
			Title: "Filter Feed: This Task", Description: "Toggle filter scoping Feed to the selected composer task.",
			Tier: "atomic", Mode: "normal", DefaultKey: "F k", ShortLabel: "filter task",
			When: "page==feed",
		},
		{
			ID: "feed.filter_reset", Noun: "feed", Verb: "filter_reset",
			Title: "Reset Feed filters", Description: "Clear all active Feed filter toggles.",
			Tier: "atomic", Mode: "normal", DefaultKey: "F 0", ShortLabel: "clear filters",
			When: "page==feed",
		},

		// --- Deterministic + AI Pipeline Automation Actions (minor.pipeline) ---
		{
			ID: "pipeline.list", Noun: "pipeline", Verb: "list",
			Title: "List pipelines", Description: "List all configured deterministic and AI pipelines.",
			Tier: "atomic", Mode: "minor.pipeline",
		},
		{
			ID: "pipeline.pick", Noun: "pipeline", Verb: "pick",
			Title: "Pick pipeline", Description: "Open fuzzy picker to jump directly to any configured pipeline.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g k", ShortLabel: "pick pipeline",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pipeline"},
			},
		},
		{
			ID: "pipeline.run", Noun: "pipeline", Verb: "run",
			Title: "Run pipeline", Description: "Execute a reusable pipeline's deterministic shell/gate/record steps and AI agent steps (optionally bound to a task).",
			Tier: "high", Mode: "minor.pipeline", DefaultKey: "r", ShortLabel: "run pipeline",
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pipeline", Required: true},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
			},
		},
		{
			ID: "pipeline.status", Noun: "pipeline", Verb: "status",
			Title: "Inspect pipeline run", Description: "Show step-by-step execution status and logs for a pipeline run.",
			Tier: "atomic", Mode: "minor.pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run", Required: true},
			},
		},
		{
			ID: "pipeline.advance", Noun: "pipeline", Verb: "advance",
			Title: "Approve / advance pipeline step", Description: "Approve the waiting QA gate or mark the active serial agent step done to advance to the next stage.",
			Tier: "mid", Mode: "minor.pipeline", DefaultKey: "a", ShortLabel: "approve step",
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run"},
				{Name: "note", Type: "string"},
			},
		},
		{
			ID: "pipeline.cancel", Noun: "pipeline", Verb: "cancel",
			Title: "Cancel active pipeline run", Description: "Stop the active stage's agent pane and cancel the running pipeline.",
			Tier: "mid", Mode: "minor.pipeline", DefaultKey: "x", ShortLabel: "cancel run", Destructive: true,
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run"},
			},
		},
		{
			ID: "pipeline.pause", Noun: "pipeline", Verb: "pause",
			Title: "Pause pipeline run", Description: "Pause an active pipeline run cleanly between steps until resumed or cancelled.",
			Tier: "mid", Mode: "minor.pipeline", DefaultKey: "P", ShortLabel: "pause run",
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run"},
			},
		},
		{
			ID: "pipeline.resume", Noun: "pipeline", Verb: "resume",
			Title: "Resume pipeline run", Description: "Resume a paused pipeline run right where it left off.",
			Tier: "mid", Mode: "minor.pipeline", DefaultKey: "R", ShortLabel: "resume run",
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run"},
			},
		},
		{
			ID: "pipeline.open_pane", Noun: "pipeline", Verb: "open_pane",
			Title: "Open active stage pane", Description: "Jump directly to the live terminal pane of the running pipeline stage.",
			Tier: "mid", Mode: "minor.pipeline", DefaultKey: "v", ShortLabel: "view pane",
			When: "focusedKind==pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run"},
			},
		},
		{
			ID: "pipeline.complete_step", Noun: "pipeline", Verb: "complete_step",
			Title: "Report pipeline step completion", Description: "Signal completion of a pipeline stage via MCP or CLI using BRIGHT_RUN_ID, BRIGHT_STEP_ID, BRIGHT_PANE_ID, and BRIGHT_STEP_TOKEN, with optional artifact file paths.",
			Tier: "atomic", Mode: "minor.pipeline",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Pipeline run ID (defaults to $BRIGHT_RUN_ID)"},
				{Name: "stepId", Type: "string", Description: "Pipeline step ID (defaults to $BRIGHT_STEP_ID)"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Agent pane ID (defaults to $BRIGHT_PANE_ID)"},
				{Name: "token", Type: "string", Description: "Per-step verification token (defaults to $BRIGHT_STEP_TOKEN)"},
				{Name: "status", Type: "string", Enum: []string{"passed", "failed"}, Default: "passed"},
				{Name: "summary", Type: "string", Description: "Concise stage outcome passed as {{lastOutput}} to the next step"},
				{Name: "artifacts", Type: "string", Description: "Comma- or newline-separated file paths created by this stage (registered as linked documents & handed off to next stages)"},
			},
		},
		{
			ID: "pipeline.report_artifact", Noun: "pipeline", Verb: "report_artifact",
			Title: "Report stage artifact file", Description: "Register a file path created by a pipeline stage as a linked document associated with the run, task, pane, worktree, and repo.",
			Tier: "atomic", Mode: "minor.pipeline",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true, Description: "Path to the created artifact file on disk"},
				{Name: "title", Type: "string", Description: "Optional human title (defaults to filename)"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Pipeline run ID (defaults to $BRIGHT_RUN_ID)"},
				{Name: "stepId", Type: "string", Description: "Pipeline step ID (defaults to $BRIGHT_STEP_ID)"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Agent pane ID (defaults to $BRIGHT_PANE_ID)"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Task ID (defaults to $BRIGHT_TASK_ID)"},
			},
		},
		{
			ID: "worktree.register", Noun: "worktree", Verb: "register",
			Title: "Register git worktree for run", Description: "Register a git worktree and its parent repo, attach them to the active pipeline run and task, and associate all run artifacts with them.",
			Tier: "atomic", Mode: "minor.worktree",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Required: true, Description: "Absolute path to the created git worktree directory"},
				{Name: "branch", Type: "string", Required: true, Description: "Git branch checked out in the worktree"},
				{Name: "repoPath", Type: "string", Description: "Optional primary git repository root (auto-detected from worktree if omitted)"},
				{Name: "baseBranch", Type: "string", Default: "main", Description: "Base branch used for merge-safety checks before cleanup"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Pipeline run ID (defaults to $BRIGHT_RUN_ID)"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Task ID (defaults to $BRIGHT_TASK_ID)"},
				{Name: "autoDelete", Type: "bool", Default: true, Description: "Allow delayed automatic cleanup once the pipeline run passes and branch is merged"},
			},
		},
		{
			ID: "worktree.cleanup", Noun: "worktree", Verb: "cleanup",
			Title: "Clean up git worktree", Description: "Safely remove a clean, merged git worktree and its branch (refuses dirty/unmerged unless force=true).",
			Tier: "atomic", Mode: "minor.worktree", DefaultKey: "x", ShortLabel: "cleanup worktree", Destructive: true,
			When: "focusedKind==worktree",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "worktree", Required: true},
				{Name: "force", Type: "bool", Default: false, Description: "Override clean/merged safety checks"},
			},
		},

		// --- Element-Specific Emacs Minor Mode Catalogs ---
		// 1) Pull Requests (minor.pr)
		{
			ID: "pr.create", Noun: "pr", Verb: "create",
			Title: "Create GitHub PR (optional draft)", Description: "Push active worktree branch, open a GitHub PR (draft by default), record a linked pr noun, and attach it to the pipeline run.",
			Tier: "high", Mode: "minor.pr",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Description: "PR title (defaults to linked task title)"},
				{Name: "body", Type: "string", Description: "PR description body"},
				{Name: "base", Type: "string", Default: "main"},
				{Name: "draft", Type: "bool", Default: true},
				{Name: "cwd", Type: "string", Description: "Optional checkout/worktree directory (defaults to active run worktree)"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "runId", Type: "ref", TargetKind: "run"},
			},
		},
		{
			ID: "pr.babysit", Noun: "pr", Verb: "babysit",
			Title: "Babysit PR CI -> ready & reviewers", Description: "Deterministically wait for GitHub CI checks on a PR; when all green, promote draft PR to ready and request reviewers.",
			Tier: "high", Mode: "minor.pr",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pr", Description: "PR record (defaults to active run's prId)"},
				{Name: "runId", Type: "ref", TargetKind: "run"},
				{Name: "readyOnGreen", Type: "bool", Default: true, Description: "Run gh pr ready when CI passes on a draft PR"},
				{Name: "reviewers", Type: "string", Description: "Comma-separated GitHub reviewers to request once green"},
				{Name: "pollSeconds", Type: "int", Default: 15},
				{Name: "timeoutSeconds", Type: "int", Default: 900},
			},
		},
		{
			ID: "pr.diff", Noun: "pr", Verb: "diff",
			Title: "Inspect PR diff", Description: "Open or log a diff summary for the focused pull request.",
			Tier: "mid", Mode: "minor.pr", DefaultKey: "D", ShortLabel: "PR diff",
			When:   "focusedKind==pr",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pr", Required: true}},
		},
		{
			ID: "pr.review", Noun: "pr", Verb: "review",
			Title: "Review PR with agent", Description: "Dispatch an AI agent pane to review this pull request and link the turn.",
			Tier: "high", Mode: "minor.pr", DefaultKey: "r", ShortLabel: "PR review",
			When: "focusedKind==pr",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pr", Required: true},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
			},
		},
		{
			ID: "pr.approve", Noun: "pr", Verb: "approve",
			Title: "Approve PR", Description: "Mark pull request status as approved.",
			Tier: "atomic", Mode: "minor.pr", DefaultKey: "a", ShortLabel: "approve PR",
			When:   "focusedKind==pr",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pr", Required: true}},
		},
		{
			ID: "pr.open", Noun: "pr", Verb: "open",
			Title: "Open PR URL", Description: "Record/open the pull request URL in browser.",
			Tier: "atomic", Mode: "minor.pr", DefaultKey: "o", ShortLabel: "open PR",
			When:   "focusedKind==pr",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pr", Required: true}},
		},

		// 2) Slack Messages (minor.slack_message)
		{
			ID: "slack.reply", Noun: "slack", Verb: "reply",
			Title: "Reply to Slack message", Description: "Log a reply and mark the Slack message replied.",
			Tier: "mid", Mode: "minor.slack_message", DefaultKey: "r", ShortLabel: "reply Slack",
			When: "focusedKind==slack_message",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "slack_message", Required: true},
				{Name: "text", Type: "string", Default: "Acknowledged — tracked in bright."},
			},
		},
		{
			ID: "slack.promote_task", Noun: "slack", Verb: "promote_task",
			Title: "Promote Slack message to task", Description: "Create a linked task from this Slack message and relate them.",
			Tier: "high", Mode: "minor.slack_message", DefaultKey: "t", ShortLabel: "-> task",
			When:   "focusedKind==slack_message",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "slack_message", Required: true}},
		},
		{
			ID: "slack.resolve", Noun: "slack", Verb: "resolve",
			Title: "Resolve Slack thread", Description: "Mark the Slack message resolved and read.",
			Tier: "atomic", Mode: "minor.slack_message", DefaultKey: "x", ShortLabel: "resolve",
			When:   "focusedKind==slack_message",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "slack_message", Required: true}},
		},

		// 3) Videos (minor.video)
		{
			ID: "video.play", Noun: "video", Verb: "play",
			Title: "Play video", Description: "Launch or log playback for the focused video file.",
			Tier: "atomic", Mode: "minor.video", DefaultKey: "o", ShortLabel: "play video",
			When:   "focusedKind==video",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "video", Required: true}},
		},
		{
			ID: "video.transcribe", Noun: "video", Verb: "transcribe",
			Title: "Transcribe video", Description: "Dispatch an agent/pipeline job to transcribe the video and store transcript.",
			Tier: "high", Mode: "minor.video", DefaultKey: "x", ShortLabel: "transcribe",
			When:   "focusedKind==video",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "video", Required: true}},
		},
		{
			ID: "video.extract_frames", Noun: "video", Verb: "extract_frames",
			Title: "Extract video keyframes", Description: "Create a deterministic frame-extraction step for this video.",
			Tier: "mid", Mode: "minor.video", DefaultKey: "f", ShortLabel: "keyframes",
			When:   "focusedKind==video",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "video", Required: true}},
		},

		// 4) Links (minor.link)
		{
			ID: "link.open", Noun: "link", Verb: "open",
			Title: "Open link", Description: "Open the focused URL.",
			Tier: "atomic", Mode: "minor.link", DefaultKey: "o", ShortLabel: "open link",
			When:   "focusedKind==link",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "link", Required: true}},
		},
		{
			ID: "link.summarize", Noun: "link", Verb: "summarize",
			Title: "Summarize link with agent", Description: "Send this link to an agent pane to summarize and save onto the record.",
			Tier: "high", Mode: "minor.link", DefaultKey: "s", ShortLabel: "summarize link",
			When: "focusedKind==link",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "link", Required: true},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
			},
		},
		{
			ID: "link.attach_task", Noun: "link", Verb: "attach_task",
			Title: "Attach link to task", Description: "Relate the focused link to a task.",
			Tier: "mid", Mode: "minor.link", DefaultKey: "t", ShortLabel: "attach task",
			When: "focusedKind==link",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "link", Required: true},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
			},
		},

		// 5) Documents & Artifacts (minor.document)
		{
			ID: "document.open", Noun: "document", Verb: "open",
			Title: "Open document", Description: "Open the focused document/artifact in MTM Web or default system viewer.",
			Tier: "atomic", Mode: "minor.document", DefaultKey: "o", ShortLabel: "open doc",
			When:   "focusedKind==document",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "document", Required: true}},
		},

		// 6) Code Snippets (minor.snippet)
		{
			ID: "snippet.copy", Noun: "snippet", Verb: "copy",
			Title: "Copy code snippet", Description: "Copy the focused code snippet to the system clipboard.",
			Tier: "atomic", Mode: "minor.snippet", DefaultKey: "c", ShortLabel: "copy code",
			When:   "focusedKind==snippet",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "snippet", Required: true}},
		},

		// 6b) Saved CLI Commands (minor.command + universal g ! modal for starred commands)
		{
			ID: "command.create", Noun: "command", Verb: "create",
			Title: "Save CLI command", Description: "Save a reusable CLI command with a title; star it (*) to show in the universal g ! modal.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true},
				{Name: "command", Type: "string", Required: true},
				{Name: "cwd", Type: "string"},
				{Name: "description", Type: "string"},
				{Name: "starred", Type: "bool", Default: false},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
			},
		},
		{
			ID: "command.list", Noun: "command", Verb: "list",
			Title: "List saved CLI commands", Description: "List saved CLI commands (optionally starred only).",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "starredOnly", Type: "bool", Description: "Only return starred saved CLI commands"},
			},
		},
		{
			ID: "command.run", Noun: "command", Verb: "run",
			Title: "Run saved CLI command", Description: "Open a new interactive zsh shell pane and run the saved CLI command.",
			Tier: "mid", Mode: "minor.command", DefaultKey: "r", ShortLabel: "run cmd",
			When: "focusedKind==command",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "command", Required: true},
				{Name: "cwd", Type: "string"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "parentId", Type: "ref", TargetKind: "pane"},
			},
		},
		{
			ID: "command.pick", Noun: "command", Verb: "pick",
			Title: "Starred CLI commands", Description: "Open universal modal of starred saved CLI commands; choose one to launch a new zsh shell and run it.",
			Tier: "mid", Mode: "normal", DefaultKey: "g !", ShortLabel: "starred cmds",
		},

		// 7) Questions & Q&A (minor.question)
		{
			ID: "question.ask", Noun: "question", Verb: "ask",
			Title: "Record question or Q&A", Description: "Capture one or a grouped batch of agent questions awaiting input or a user Q&A linked to a task and pane.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "title", Type: "string"},
				{Name: "details", Type: "string"},
				{Name: "questionKind", Type: "string", Enum: []string{"for_me", "my_question", "qa"}, Default: "for_me", Description: "for_me (agent decision awaiting owner input) or my_question / qa (owner-asked informational Q&A log)"},
				{Name: "direction", Type: "string", Enum: []string{"from_agent", "from_user"}, Default: "from_agent"},
				{Name: "answer", Type: "string"},
				{Name: "groupId", Type: "string", Description: "Optional group identifier for related questions"},
				{Name: "groupTitle", Type: "string", Description: "Human-readable heading for the question group"},
				{Name: "recommended", Type: "string", Description: "Recommended choice option"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "choices", Type: "json", Multiple: true},
				{Name: "questions", Type: "json", Description: "Optional batch array of question objects ({title, details, choices, recommended})"},
			},
		},
		{
			ID: "question.answer", Noun: "question", Verb: "answer",
			Title: "Answer question", Description: "Save your answer and forward it directly to the waiting agent PTY if linked.",
			Tier: "high", Mode: "minor.question", DefaultKey: "a", ShortLabel: "answer",
			When: "focusedKind==question",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "question", Required: true},
				{Name: "answer", Type: "string", Required: true},
			},
		},
		{
			ID: "question.answer_batch", Noun: "question", Verb: "answer_batch",
			Title: "Submit grouped question answers", Description: "Save answers for multiple questions at once and send one consolidated reply per waiting agent PTY.",
			Tier: "high", Mode: "normal",
			Params: []ParamSpec{
				{Name: "answers", Type: "json", Required: true, Description: "Array of {id, answer} objects (or id->answer map)"},
			},
		},
		{
			ID: "question.dismiss", Noun: "question", Verb: "dismiss",
			Title: "Dismiss question", Description: "Mark an open question dismissed.",
			Tier: "atomic", Mode: "minor.question", DefaultKey: "x", ShortLabel: "dismiss",
			When:   "focusedKind==question",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "question", Required: true}},
		},

		// 8) First-Class Reusable Pipeline Steps (minor.step — M:N via has_step)
		{
			ID: "step.create", Noun: "step", Verb: "create",
			Title: "Create reusable pipeline step", Description: "Create a standalone reusable step and optionally attach it to a pipeline via a has_step relation.",
			Tier: "atomic", Mode: "minor.step",
			Params: []ParamSpec{
				{Name: "name", Type: "string", Required: true},
				{Name: "stepKind", Type: "string", Enum: []string{"agent", "shell", "gate", "record"}, Default: "agent"},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "prompt", Type: "string"},
				{Name: "command", Type: "string"},
				{Name: "expect", Type: "string"},
				{Name: "action", Type: "string"},
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Description: "Optional pipeline to attach this step to via has_step"},
				{Name: "order", Type: "int", Description: "Optional position order on the has_step relation"},
			},
		},
		{
			ID: "step.move", Noun: "step", Verb: "move",
			Title: "Reorder pipeline step", Description: "Move a step up or down in a specific pipeline's has_step order without affecting other pipelines.",
			Tier: "atomic", Mode: "minor.step",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "step", Required: true},
				{Name: "direction", Type: "string", Enum: []string{"up", "down"}, Required: true},
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Description: "Pipeline whose has_step order to update"},
			},
		},
		{
			ID: "pipeline.attach_step", Noun: "pipeline", Verb: "attach_step",
			Title: "Attach reusable step to pipeline", Description: "Attach any existing standalone step to a pipeline via an ordered has_step relation (many-to-many).",
			Tier: "atomic", Mode: "minor.step", DefaultKey: "A", ShortLabel: "attach step",
			When: "focusedKind==step",
			Params: []ParamSpec{
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Required: true},
				{Name: "stepId", Type: "ref", TargetKind: "step", Required: true},
				{Name: "order", Type: "int", Description: "Optional position order in this pipeline"},
			},
		},
		{
			ID: "pipeline.detach_step", Noun: "pipeline", Verb: "detach_step",
			Title: "Detach step from pipeline", Description: "Remove a step from this pipeline's has_step relations without deleting the reusable step record.",
			Tier: "atomic", Mode: "minor.step", DefaultKey: "x", ShortLabel: "detach step",
			When: "focusedKind==step",
			Params: []ParamSpec{
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Required: true},
				{Name: "stepId", Type: "ref", TargetKind: "step", Required: true},
			},
		},
		{
			ID: "pipeline.add_step", Noun: "pipeline", Verb: "add_step",
			Title: "Add pipeline step", Description: "Add a new human-friendly step (agent, shell, gate, or record) to a pipeline without editing JSON.",
			Tier: "atomic", Mode: "minor.pipeline", ShortLabel: "add step",
			Params: []ParamSpec{
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Required: true},
				{Name: "name", Type: "string", Required: true},
				{Name: "stepKind", Type: "string", Enum: []string{"agent", "shell", "gate", "record"}, Default: "agent"},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "prompt", Type: "string"},
				{Name: "command", Type: "string"},
				{Name: "expect", Type: "string"},
				{Name: "action", Type: "string"},
				{Name: "order", Type: "int", Description: "Optional position order in this pipeline"},
			},
		},
		{
			ID: "pipeline.move_step", Noun: "pipeline", Verb: "move_step",
			Title: "Reorder pipeline step", Description: "Move a step up or down in a pipeline's step list.",
			Tier: "atomic", Mode: "minor.pipeline", ShortLabel: "move step",
			Params: []ParamSpec{
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Required: true},
				{Name: "stepId", Type: "ref", TargetKind: "step", Required: true},
				{Name: "direction", Type: "string", Enum: []string{"up", "down"}, Required: true},
			},
		},
		{
			ID: "pipeline.remove_step", Noun: "pipeline", Verb: "remove_step",
			Title: "Remove step from pipeline", Description: "Remove a step from a pipeline's step list (optionally archiving the step record).",
			Tier: "atomic", Mode: "minor.pipeline", ShortLabel: "remove step",
			Params: []ParamSpec{
				{Name: "pipelineId", Type: "ref", TargetKind: "pipeline", Required: true},
				{Name: "stepId", Type: "ref", TargetKind: "step", Required: true},
				{Name: "delete", Type: "bool", Default: false, Description: "Also archive the step record itself"},
			},
		},

		// 9) Recurring Schedules, Agent Loops & Reminders (minor.schedule)
		{
			ID: "schedule.create", Noun: "schedule", Verb: "create",
			Title: "Create recurring schedule / loop", Description: "Create a customizable recurring timer or agent prompt loop that runs any catalog action.",
			Tier: "atomic", Mode: "minor.schedule",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true},
				{Name: "everySeconds", Type: "int", Default: 300},
				{Name: "action", Type: "string", Default: "pane.spawn"},
				{Name: "harness", Type: "ref", TargetKind: "harness"},
				{Name: "prompt", Type: "string"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "maxRuns", Type: "int", Default: 0},
				{Name: "enabled", Type: "bool", Default: true},
			},
		},
		{
			ID: "schedule.toggle", Noun: "schedule", Verb: "toggle",
			Title: "Enable / disable schedule", Description: "Toggle a recurring schedule or agent loop active/paused.",
			Tier: "atomic", Mode: "minor.schedule", DefaultKey: "space", ShortLabel: "toggle",
			When:   "focusedKind==schedule",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "schedule", Required: true}},
		},
		{
			ID: "schedule.run_now", Noun: "schedule", Verb: "run_now",
			Title: "Run schedule now", Description: "Immediately trigger the scheduled action or agent loop once.",
			Tier: "high", Mode: "minor.schedule", DefaultKey: "r", ShortLabel: "run now",
			When:   "focusedKind==schedule",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "schedule", Required: true}},
		},

		// 10) First-Class Pomodoro Timers (minor.pomodoro + global `g p`)
		{
			ID: "pomodoro.start", Noun: "pomodoro", Verb: "start",
			Title: "Start Pomodoro focus", Description: "Start or resume Pomodoro focus timer (tints UI background/accent to focus colors).",
			Tier: "atomic", Mode: "minor.pomodoro", DefaultKey: "s", ShortLabel: "start pomo",
			When:   "focusedKind==pomodoro",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pomodoro", Default: "pomo-default"}},
		},
		{
			ID: "pomodoro.pause", Noun: "pomodoro", Verb: "pause",
			Title: "Pause Pomodoro", Description: "Pause the running Pomodoro timer (tints UI to paused color).",
			Tier: "atomic", Mode: "minor.pomodoro", DefaultKey: "P", ShortLabel: "pause pomo",
			When:   "focusedKind==pomodoro",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pomodoro", Default: "pomo-default"}},
		},
		{
			ID: "pomodoro.stop", Noun: "pomodoro", Verb: "stop",
			Title: "Stop Pomodoro", Description: "Stop Pomodoro and restore normal theme colors.",
			Tier: "atomic", Mode: "minor.pomodoro", DefaultKey: "x", ShortLabel: "stop pomo",
			When:   "focusedKind==pomodoro",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pomodoro", Default: "pomo-default"}},
		},
		{
			ID: "pomodoro.toggle", Noun: "pomodoro", Verb: "toggle",
			Title: "Toggle Pomodoro focus/pause", Description: "Quickly start, pause, or resume the active Pomodoro timer from anywhere.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g p", ShortLabel: "pomodoro",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pomodoro", Default: "pomo-default"}},
		},
		{
			ID: "pomodoro.pick", Noun: "pomodoro", Verb: "pick",
			Title: "Pick Pomodoro mode / timer", Description: "Open fuzzy picker to choose a Pomodoro timer or set its exact state (focus, break, paused, stopped).",
			Tier: "atomic", Mode: "normal", DefaultKey: "g P", ShortLabel: "pick pomo",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "pomodoro"},
				{Name: "state", Type: "string", Enum: []string{"focus", "break", "paused", "stopped"}},
			},
		},
		{
			ID: "pomodoro.reset", Noun: "pomodoro", Verb: "reset",
			Title: "Reset Pomodoro", Description: "Reset Pomodoro countdown to full focusMinutes.",
			Tier: "atomic", Mode: "minor.pomodoro", DefaultKey: "R", ShortLabel: "reset pomo",
			When:   "focusedKind==pomodoro",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "pomodoro", Default: "pomo-default"}},
		},

		// --- Navigation, UI, Modes & Config Actions ---
		{
			ID: "ui.page.prev", Noun: "ui", Verb: "page_prev",
			Title: "Previous page", Description: "Switch to the previous workspace page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "[", ShortLabel: "prev page",
		},
		{
			ID: "ui.page.next", Noun: "ui", Verb: "page_next",
			Title: "Next page", Description: "Switch to the next workspace page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "]", ShortLabel: "next page",
		},
		{
			ID: "ui.page.goto", Noun: "ui", Verb: "page_goto",
			Title: "Jump to page", Description: "Switch directly to a named or numbered workspace page.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{{Name: "page", Type: "string", Required: true, Enum: []string{"focus", "feed", "agents", "tasks", "pipelines", "data", "config", "questions", "prototypes", "files", "replay", "today", "schedules"}}},
		},
		{
			ID: "ui.page.pick", Noun: "ui", Verb: "page_pick",
			Title: "Pick page / tab / noun", Description: "Open fuzzy picker to jump directly to any workspace page, custom page, Config tab, or Data noun table.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g j", ShortLabel: "pick page",
			Params: []ParamSpec{{Name: "page", Type: "string"}},
		},
		{
			ID: "page.create", Noun: "page", Verb: "create",
			Title: "Create custom page", Description: "Create an agent- or user-authored custom TUI page (Markdown body or declarative JSON blocks) linked to a task, project, or pane.",
			Tier: "mid", Mode: "normal", ShortLabel: "new page",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true, Description: "Page title"},
				{Name: "kind", Type: "enum", Enum: []string{"markdown", "blocks"}, Description: "Page renderer: markdown (default) or blocks (declarative JSON blocks)"},
				{Name: "body", Type: "string", Description: "Markdown content (when kind=markdown)"},
				{Name: "blocks", Type: "json", Description: "JSON array of declarative UI blocks (heading, text, callout, kv, table, checklist, code, records, divider)"},
				{Name: "summary", Type: "string", Description: "Short one-line summary shown in pickers and lists"},
				{Name: "slug", Type: "string", Description: "Optional stable ID/slug (e.g. architecture-audit) for idempotent updates"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Optional task to attach this page to"},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project to attach this page to"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Optional producing pane ID (defaults to $BRIGHT_PANE_ID if set)"},
				{Name: "pinned", Type: "bool", Description: "Pin this page to the top of page pickers"},
			},
		},
		{
			ID: "page.update", Noun: "page", Verb: "update",
			Title: "Update custom page", Description: "Update title, summary, Markdown body, JSON blocks, or pinned/unread flags on an existing custom page.",
			Tier: "mid", Mode: "minor.page", ShortLabel: "update page",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "page", Required: true, Description: "Page ID or slug"},
				{Name: "title", Type: "string", Description: "Updated title"},
				{Name: "kind", Type: "enum", Enum: []string{"markdown", "blocks"}, Description: "Renderer kind"},
				{Name: "body", Type: "string", Description: "Updated Markdown body"},
				{Name: "blocks", Type: "json", Description: "Updated declarative JSON blocks array"},
				{Name: "summary", Type: "string", Description: "Updated summary"},
				{Name: "pinned", Type: "bool", Description: "Pinned state"},
				{Name: "unread", Type: "bool", Description: "Unread state"},
			},
		},
		{
			ID: "page.list", Noun: "page", Verb: "list",
			Title: "List custom pages", Description: "List all agent- and user-authored custom TUI pages (optionally filtered by task, project, or pinned).",
			Tier: "atomic", Mode: "normal", ShortLabel: "list pages",
			Params: []ParamSpec{
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Filter by task"},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Filter by project"},
				{Name: "pinnedOnly", Type: "bool", Description: "Show only pinned pages"},
			},
		},
		{
			ID: "page.open", Noun: "page", Verb: "open",
			Title: "Open custom page", Description: "Open a custom TUI page directly or pick from all custom pages (g v).",
			Tier: "mid", Mode: "normal", DefaultKey: "g v", ShortLabel: "custom pages",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "page", Description: "Page ID or slug (omit to open picker)"},
			},
		},
		{
			ID: "web.open", Noun: "web", Verb: "open",
			Title: "Open Web UI in browser", Description: "Open the live local bright Web UI dashboard in your browser (g W or `bright web open`).",
			Tier: "mid", Mode: "normal", DefaultKey: "g W", ShortLabel: "web UI",
		},
		{
			ID: "ui.prototype.show", Noun: "ui", Verb: "prototype_show",
			Title: "Show prototype", Description: "Open the Prototypes page on a model tab, a design skill tab and a component kind. Omitted choices stay as they are.",
			Tier: "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "model", Type: "string", Enum: []string{"neon", "astra", "opus", "fable"}},
				{Name: "skill", Type: "string", Enum: []string{"create-agent-tui", "tui-design-gfargo", "tui-design-hyperskills", "tui-design-pageton", "tui-experiences-ofam"}},
				{Name: "component", Type: "string", Enum: []string{"page", "list", "record", "form", "overlay", "feedback"}},
			},
		},
		{
			ID: "ui.prototype.live", Noun: "ui", Verb: "prototype_live",
			Title: "Play with prototype", Description: "Give the keyboard to the prototype on stage, or take it back with live=false.",
			Tier: "atomic", Mode: "normal", DefaultKey: "enter", ShortLabel: "play", When: "page==prototypes && !hasFocus",
			Params: []ParamSpec{{Name: "live", Type: "bool", Default: true}},
		},
		{
			ID: "ui.prototype.reset", Noun: "ui", Verb: "prototype_reset",
			Title: "Reset prototype", Description: "Rebuild the prototype on stage with fresh state.",
			Tier: "atomic", Mode: "normal", DefaultKey: "r", ShortLabel: "reset", When: "page==prototypes && !hasFocus",
		},
		{
			ID: "ui.prototype.full", Noun: "ui", Verb: "prototype_full",
			Title: "Toggle full stage", Description: "Hide or show the component list and Inspector beside the prototype stage.",
			Tier: "atomic", Mode: "normal", DefaultKey: "f", ShortLabel: "full stage", When: "page==prototypes && !hasFocus",
		},
		{
			ID: "ui.palette.open", Noun: "ui", Verb: "palette",
			Title: "Command palette", Description: "Open fuzzy-searchable command palette over all catalog actions.",
			Tier: "atomic", Mode: "normal", DefaultKey: ":", ShortLabel: "commands",
		},
		{
			ID: "ui.actions.open", Noun: "ui", Verb: "actions",
			Title: "Contextual actions", Description: "Open action picker filtered to active minor modes.",
			Tier: "atomic", Mode: "normal", DefaultKey: ";", ShortLabel: "actions",
		},
		{
			ID: "ui.help.open", Noun: "ui", Verb: "help",
			Title: "Contextual help", Description: "Show active major mode, active Emacs minor modes, and live keybindings.",
			Tier: "atomic", Mode: "normal", DefaultKey: "?", ShortLabel: "help",
		},
		{
			ID: "ui.inspector.toggle", Noun: "ui", Verb: "toggle_inspector",
			Title: "Toggle inspector", Description: "Show or hide the right-hand Inspector drawer.",
			Tier: "atomic", Mode: "normal", DefaultKey: "I", ShortLabel: "inspector",
		},
		{
			ID: "ui.inspector.pin", Noun: "ui", Verb: "pin_inspector",
			Title: "Pin / freeze inspector", Description: "Pin or unpin the Inspector on the focused record (or a specified record) while navigating elsewhere.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g i", ShortLabel: "pin inspector",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Optional noun kind to pin"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Description: "Optional record ID to pin"},
				{Name: "unpin", Type: "bool", Description: "Unpin back to live-follow focus"},
			},
		},
		{
			ID: "ui.tasks_drawer.toggle", Noun: "ui", Verb: "toggle_tasks_drawer",
			Title: "Toggle tasks modal", Description: "Open or close the quick Tasks modal over any page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "T", ShortLabel: "tasks modal",
		},
		{
			ID: "ui.search.open", Noun: "ui", Verb: "search",
			Title: "Search / filter", Description: "Filter items on the current page.",
			Tier: "atomic", Mode: "normal", DefaultKey: "/", ShortLabel: "search",
		},
		{
			ID: "ui.filter_tag", Noun: "ui", Verb: "filter_tag",
			Title: "Filter by tag", Description: "Open fuzzy tag picker to filter views globally by tag (or clear tag filter).",
			Tier: "mid", Mode: "normal", DefaultKey: "g #", ShortLabel: "tag filter",
			Params: []ParamSpec{
				{Name: "tag", Type: "string", Description: "Optional tag name (empty clears filter)"},
			},
		},
		{
			ID: "ui.filter_project", Noun: "ui", Verb: "filter_project",
			Title: "Filter by project", Description: "Open fuzzy project picker to filter views globally by project and apply its theme (or clear filter).",
			Tier: "mid", Mode: "normal", DefaultKey: "g @", ShortLabel: "project filter",
			Params: []ParamSpec{
				{Name: "project", Type: "ref", TargetKind: "project", Description: "Optional project to scope views to (empty clears filter)"},
			},
		},
		{
			ID: "ui.filter_mode.cycle", Noun: "ui", Verb: "cycle_filter_mode",
			Title: "Cycle filter mode", Description: "Cycle active filter mode across applicable filter_mode records (fuzzy, substring, regex, exact, and noun-specific modes).",
			Tier: "atomic", Mode: "insert", When: "overlayOpen || filtering", ShortLabel: "filter mode",
			Params: []ParamSpec{
				{Name: "mode", Type: "string", Description: "Optional explicit filter_mode ID or match type (fuzzy, substring, regex, exact, binding.key, binding.action)"},
			},
		},
		{
			ID: "ui.contextual_settings", Noun: "ui", Verb: "contextual_settings",
			Title: "Contextual settings", Description: "Open settings relevant to the current page/view with inline toggles and universal record-form editing.",
			Tier: "mid", Mode: "normal", DefaultKey: "g ,", ShortLabel: "page settings",
			Params: []ParamSpec{
				{Name: "page", Type: "string", Description: "Optional page ID to scope settings to (defaults to current page)"},
				{Name: "all", Type: "bool", Default: false, Description: "Show all settings instead of scoping to the active page"},
			},
		},
		{
			ID: "ui.indicators.help", Noun: "ui", Verb: "indicators_help",
			Title: "Rendered indicators help", Description: "List every status, badge, priority, and dot rendered on the current screen (including covered items) with live counts, meanings, and owner highlighting.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g ?", ShortLabel: "indicators",
		},
		{
			ID: "attachment.paste", Noun: "attachment", Verb: "paste",
			Title: "Paste clipboard attachment", Description: "Capture the clipboard (image, file, or text) to XDG attachments, record an attachment noun, and insert @path when editing.",
			Tier: "atomic", Mode: "normal", ShortLabel: "attach",
		},

		// --- First-Class Workspace Scopes ---
		{
			ID: "scope.list", Noun: "scope", Verb: "list",
			Title: "List scopes", Description: "List all first-class workspace scopes (highlighting the active scope).",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "search", Type: "string", Description: "Optional substring filter"},
				{Name: "includeArchived", Type: "bool", Default: false},
			},
		},
		{
			ID: "scope.create", Noun: "scope", Verb: "create",
			Title: "Create scope", Description: "Create a first-class workspace scope binding projects, tasks, panes, tags, layout, and filter query.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true},
				{Name: "description", Type: "string"},
				{Name: "icon", Type: "string", Default: "◎"},
				{Name: "color", Type: "string", Enum: []string{"violet", "cyan", "emerald", "amber", "blue", "rose", "magenta", "pink"}, Default: "violet"},
				{Name: "projects", Type: "string", Description: "Comma-separated project IDs (or array in MCP)"},
				{Name: "tasks", Type: "string", Description: "Comma-separated task IDs (or array in MCP)"},
				{Name: "panes", Type: "string", Description: "Comma-separated pane IDs (or array in MCP)"},
				{Name: "sidePanes", Type: "string", Description: "Comma-separated side-pane IDs (or array in MCP)"},
				{Name: "tags", Type: "string", Description: "Comma-separated tag names (or array in MCP)"},
				{Name: "tagMatch", Type: "string", Enum: []string{"any", "all"}, Default: "any", Description: "Tag matching mode: any (OR, default) or all (AND)"},
				{Name: "layout", Type: "string", Enum: []string{"grid", "columns", "stack", "focus"}},
				{Name: "filterQuery", Type: "string"},
				{Name: "defaultPage", Type: "string"},
				{Name: "pinned", Type: "bool", Default: false},
				{Name: "activate", Type: "bool", Default: false, Description: "Activate this scope immediately after creation"},
			},
		},
		{
			ID: "scope.use", Noun: "scope", Verb: "use",
			Title: "Use scope", Description: "Activate a workspace scope by ID or title, preserving the previous scope's workspace state.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "scope", Required: true, Description: "Scope ID or title to activate"},
				{Name: "prevPage", Type: "string", Description: "Optional page snapshot to save on outgoing scope"},
				{Name: "prevLayout", Type: "string", Description: "Optional mux layout snapshot to save on outgoing scope"},
				{Name: "prevFilterQuery", Type: "string", Description: "Optional filter query snapshot to save on outgoing scope"},
			},
		},
		{
			ID: "scope.clear", Noun: "scope", Verb: "clear",
			Title: "Clear scope", Description: "Clear the active workspace scope and return to the unscoped global view.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "prevPage", Type: "string", Description: "Optional page snapshot to save on outgoing scope"},
				{Name: "prevLayout", Type: "string", Description: "Optional mux layout snapshot to save on outgoing scope"},
				{Name: "prevFilterQuery", Type: "string", Description: "Optional filter query snapshot to save on outgoing scope"},
			},
		},
		{
			ID: "scope.bind", Noun: "scope", Verb: "bind",
			Title: "Bind to scope", Description: "Bind a project, task, pane, side pane, or tag to a workspace scope and record an includes edge.",
			Tier: "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "scopeId", Type: "ref", TargetKind: "scope", Description: "Target scope (defaults to active scope)"},
				{Name: "ref", Type: "string", Description: "Target ref in kind:id form (project:..., task:..., pane:..., sidePane:...)"},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project to bind"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Optional task to bind"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Optional pane to bind"},
				{Name: "sidePaneId", Type: "ref", TargetKind: "pane", Description: "Optional side pane to bind"},
				{Name: "sidePane", Type: "bool", Default: false, Description: "Bind paneId as a side pane"},
				{Name: "tag", Type: "string", Description: "Optional tag name to bind"},
			},
		},
		{
			ID: "scope.unbind", Noun: "scope", Verb: "unbind",
			Title: "Unbind from scope", Description: "Unbind a project, task, pane, side pane, or tag from a workspace scope and remove its includes edge.",
			Tier: "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "scopeId", Type: "ref", TargetKind: "scope", Description: "Target scope (defaults to active scope)"},
				{Name: "ref", Type: "string", Description: "Target ref in kind:id form (project:..., task:..., pane:..., sidePane:...)"},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project to unbind"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Optional task to unbind"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Optional pane to unbind"},
				{Name: "sidePaneId", Type: "ref", TargetKind: "pane", Description: "Optional side pane to unbind"},
				{Name: "sidePane", Type: "bool", Default: false, Description: "Unbind paneId from side panes"},
				{Name: "tag", Type: "string", Description: "Optional tag name to unbind"},
			},
		},
		{
			ID: "scope.active", Noun: "scope", Verb: "active",
			Title: "Active scope", Description: "Show the currently active workspace scope and its bound item counts.",
			Tier: "atomic", Mode: "normal",
		},
		{
			ID: "scope.pick", Noun: "scope", Verb: "pick",
			Title: "Pick scope", Description: "Open the fuzzy workspace scope switcher (or switch directly when id is given).",
			Tier: "mid", Mode: "normal", DefaultKey: "g w", ShortLabel: "switch scope",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "scope", Description: "Optional scope to activate directly"},
			},
		},

		// --- First-Class Projects & Many-to-Many Context Assignment ---
		{
			ID: "project.list", Noun: "project", Verb: "list",
			Title: "List projects", Description: "List all first-class projects with their icon, color, theme, and status.",
			Tier: "atomic", Mode: "minor.project",
			Params: []ParamSpec{
				{Name: "status", Type: "string", Enum: []string{"active", "paused", "done"}},
				{Name: "includeArchived", Type: "bool", Default: false},
			},
		},
		{
			ID: "project.create", Noun: "project", Verb: "create",
			Title: "Create project", Description: "Create a new first-class project with custom icon, color, and optional theme.",
			Tier: "atomic", Mode: "minor.project",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true},
				{Name: "icon", Type: "string", Default: "◈"},
				{Name: "color", Type: "string", Enum: []string{"cyan", "emerald", "amber", "violet", "blue", "rose", "magenta", "pink"}, Default: "cyan"},
				{Name: "themeId", Type: "ref", TargetKind: "theme"},
				{Name: "status", Type: "string", Enum: []string{"active", "paused", "done"}, Default: "active"},
				{Name: "description", Type: "string"},
				{Name: "cwd", Type: "string"},
			},
		},
		{
			ID: "project.assign", Noun: "project", Verb: "assign",
			Title: "Assign to projects", Description: "Assign any record (task, link, doc, PR, snippet, etc.) to one or more projects (many-to-many).",
			Tier: "mid", Mode: "normal", DefaultKey: "@", ShortLabel: "projects",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "projects", Type: "string", Description: "Comma-separated project titles or IDs (or array in MCP) to sync"},
				{Name: "add", Type: "ref", TargetKind: "project", Description: "Optional single project to attach without removing existing projects"},
				{Name: "remove", Type: "ref", TargetKind: "project", Description: "Optional single project to detach"},
			},
		},
		{
			ID: "project.items", Noun: "project", Verb: "items",
			Title: "List project items", Description: "List every task, dir, context item, link, document, PR, snippet, or other record linked to a project.",
			Tier: "atomic", Mode: "minor.project", DefaultKey: "v", ShortLabel: "project items",
			When: "focusedKind==project",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "project", Required: true},
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Optional noun kind filter"},
				{Name: "search", Type: "string", Description: "Optional substring filter"},
			},
		},
		{
			ID: "project.add_dir", Noun: "project", Verb: "add_dir",
			Title: "Assign directory to project", Description: "Assign a working directory (expanding ~) to a project as a dir record and update project dirs/cwd.",
			Tier: "atomic", Mode: "minor.project", ShortLabel: "add dir",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "project", Description: "Project ID (defaults to $BRIGHT_PROJECT_ID or current task/pane project)"},
				{Name: "path", Type: "string", Required: true, Description: "Filesystem directory path (supports ~)"},
				{Name: "title", Type: "string", Description: "Optional human label (defaults to folder basename)"},
				{Name: "description", Type: "string", Description: "Optional description of this directory"},
				{Name: "setCwd", Type: "bool", Default: false, Description: "Also set as the project's primary cwd even if one is already set"},
			},
		},
		{
			ID: "project.context", Noun: "project", Verb: "context",
			Title: "Fetch project context", Description: "Return the project's metadata, assigned directories, saved context items, attached docs/links/pages/commands, and active tasks.",
			Tier: "atomic", Mode: "minor.project", DefaultKey: "C", ShortLabel: "project context",
			When: "focusedKind==project",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "project", Description: "Project ID (defaults to $BRIGHT_PROJECT_ID, current task/pane project, or active project)"},
			},
		},
		{
			ID: "project.add_context", Noun: "project", Verb: "add_context",
			Title: "Save context item to project", Description: "Save a new context item (note, instruction, file, URL, snippet, command, or reference) directly onto a project, or attach an existing record as project context.",
			Tier: "atomic", Mode: "minor.project", DefaultKey: "c", ShortLabel: "add context",
			When: "focusedKind==project",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "project", Description: "Project ID (defaults to $BRIGHT_PROJECT_ID or current task/pane project)"},
				{Name: "title", Type: "string", Description: "Short title for the saved context item"},
				{Name: "contextKind", Type: "string", Enum: []string{"note", "instruction", "file", "url", "snippet", "command", "reference"}, Default: "note"},
				{Name: "body", Type: "string", Description: "Context text, instructions, notes, or snippet body"},
				{Name: "path", Type: "string", Description: "Optional file or directory path"},
				{Name: "url", Type: "string", Description: "Optional URL"},
				{Name: "pinned", Type: "bool", Default: false, Description: "Pin this context item to the top of project context"},
				{Name: "refKind", Type: "ref", TargetKind: "noun", Description: "Optional existing record kind to attach as context"},
				{Name: "refId", Type: "ref", TargetKindFrom: "refKind", Description: "Optional existing record to attach as context"},
			},
		},
		{
			ID: "project.capture", Noun: "project", Verb: "capture",
			Title: "Add to project", Description: "Open tree-walking multiselect over the focused record's properties and relations to save refs, dirs, and context items to a project.",
			Tier: "mid", Mode: "normal", DefaultKey: "g C", ShortLabel: "add to project",
			When: "hasFocus",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Target project (defaults to active project or $BRIGHT_PROJECT_ID)"},
				{Name: "selections", Type: "string", Description: "Comma-separated selections (ref:kind:id or prop:kind:id:propName, or array in MCP)"},
			},
		},
		{
			ID: "context.attach", Noun: "context", Verb: "attach",
			Title: "Search & attach context", Description: "Search/filter links, docs, PRs, snippets, and other dot items and attach them many-to-many to projects and/or tasks.",
			Tier: "mid", Mode: "normal", DefaultKey: "g c", ShortLabel: "attach context",
			Params: []ParamSpec{
				{Name: "targetKind", Type: "ref", TargetKind: "noun", Required: true, Description: "Target record kind (project, task, or context item)"},
				{Name: "targetId", Type: "ref", TargetKindFrom: "targetKind", Required: true, Description: "Target project, task, or context item"},
				{Name: "items", Type: "string", Description: "Comma-separated kind:id refs (or array in MCP) to sync many-to-many"},
				{Name: "addKind", Type: "ref", TargetKind: "noun", Description: "Optional single item kind to attach"},
				{Name: "addId", Type: "ref", TargetKindFrom: "addKind", Description: "Optional single item to attach"},
				{Name: "removeKind", Type: "ref", TargetKind: "noun", Description: "Optional single item kind to detach"},
				{Name: "removeId", Type: "ref", TargetKindFrom: "removeKind", Description: "Optional single item to detach"},
			},
		},

		// --- Universal Tagging & Tag-Driven Actions ---
		{
			ID: "tag.list", Noun: "tag", Verb: "list",
			Title: "List tags", Description: "List all first-class tags with usage counts and queue defaults.",
			Tier: "atomic", Mode: "normal",
		},
		{
			ID: "tag.create", Noun: "tag", Verb: "create",
			Title: "Create tag", Description: "Create a new universal tag (optionally bound to a default pipeline or action).",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "name", Type: "string", Required: true},
				{Name: "color", Type: "string", Enum: []string{"pink", "cyan", "emerald", "amber", "violet", "blue", "rose", "muted"}, Default: "pink"},
				{Name: "description", Type: "string"},
				{Name: "defaultPipelineId", Type: "ref", TargetKind: "pipeline"},
				{Name: "defaultAction", Type: "string"},
			},
		},
		{
			ID: "tag.add", Noun: "tag", Verb: "add",
			Title: "Add tag to record", Description: "Attach a tag to any record (auto-creating the tag if new).",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "tag", Type: "string", Required: true},
			},
		},
		{
			ID: "tag.remove", Noun: "tag", Verb: "remove",
			Title: "Remove tag from record", Description: "Detach a tag from any record.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "tag", Type: "string", Required: true},
			},
		},
		{
			ID: "tag.set", Noun: "tag", Verb: "set",
			Title: "Edit record tags", Description: "Open multi-select tag picker or set the full tag list on any record.",
			Tier: "mid", Mode: "normal", DefaultKey: "#", ShortLabel: "tags",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
				{Name: "tags", Type: "string", Description: "Comma-separated tag names (or array in MCP)"},
			},
		},
		{
			ID: "tag.records", Noun: "tag", Verb: "records",
			Title: "List records with tag", Description: "List every record across all nouns carrying the given tag.",
			Tier: "atomic", Mode: "minor.tag", DefaultKey: "v", ShortLabel: "tagged items",
			When: "focusedKind==tag",
			Params: []ParamSpec{
				{Name: "tag", Type: "string", Required: true},
				{Name: "kind", Type: "ref", TargetKind: "noun"},
			},
		},
		{
			ID: "tag.run_action", Noun: "tag", Verb: "run_action",
			Title: "Run action on tagged records", Description: "Execute a catalog action (or the tag's default pipeline/action) across records carrying this tag; supports limit and removeTagAfter for queue unloading.",
			Tier: "high", Mode: "minor.tag", DefaultKey: "r", ShortLabel: "run on tag",
			When: "focusedKind==tag",
			Params: []ParamSpec{
				{Name: "tag", Type: "string", Required: true},
				{Name: "action", Type: "string", Description: "Catalog action name (defaults to tag's defaultPipelineId or defaultAction)"},
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Optional noun kind filter (e.g. task)"},
				{Name: "limit", Type: "int", Description: "Max items to process (0 = all; 1 = pop next queued item)"},
				{Name: "removeTagAfter", Type: "bool", Description: "Remove the tag from each processed record after running"},
				{Name: "args", Type: "json", Description: "Extra arguments merged into each action invocation"},
			},
		},
		{
			ID: "view.use", Noun: "view", Verb: "use",
			Title: "Use view", Description: "Choose the view that draws a noun's records in one shape (show is the record page). On a record page it opens a picker of every view; record.show is the plain page for any noun.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g V", ShortLabel: "view", When: "page==show",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "The noun whose records the view draws"},
				{Name: "shape", Type: "string", Default: "show", Description: "Where the view goes: show is the record page"},
				{Name: "view", Type: "ref", TargetKind: "view", Required: true, Description: "The view to use. record.show is the plain page for any noun"},
			},
		},
		{
			ID: "ui.theme.cycle", Noun: "ui", Verb: "cycle_theme",
			Title: "Cycle theme", Description: "Cycle active color theme and repaint immediately.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g t", ShortLabel: "theme",
		},
		{
			ID: "ui.theme.pick", Noun: "ui", Verb: "pick_theme",
			Title: "Pick theme", Description: "Open fuzzy picker to select any color theme directly and repaint immediately.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g T", ShortLabel: "pick theme",
			Params: []ParamSpec{{Name: "theme", Type: "ref", TargetKind: "theme"}},
		},
		{
			ID: "ui.minor_mode.toggle", Noun: "ui", Verb: "toggle_minor_mode",
			Title: "Toggle minor mode", Description: "Enable or disable an Emacs-style minor mode by name.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{{Name: "mode", Type: "ref", TargetKind: "mode", Required: true}},
		},
		{
			ID: "ui.quit", Noun: "ui", Verb: "quit",
			Title: "Quit bright", Description: "Cleanly stop live PTYs and exit the TUI.",
			Tier: "atomic", Mode: "normal", DefaultKey: "ctrl+q", ShortLabel: "quit",
		},
		{
			ID: "catalog.list", Noun: "catalog", Verb: "list",
			Title: "Inspect action catalog", Description: "Dump every registered action with its params, mode, and default key.",
			Tier: "atomic", Mode: "normal",
		},
		{
			ID: "service.create", Noun: "service", Verb: "create",
			Title: "Register running service", Description: "Record a running local server or background service started by a pane with URL, port, and PID.",
			Tier: "atomic", Mode: "minor.service",
			Params: []ParamSpec{
				{Name: "title", Type: "string"},
				{Name: "url", Type: "string"},
				{Name: "port", Type: "int"},
				{Name: "pid", Type: "int"},
				{Name: "command", Type: "string"},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
			},
		},
		{
			ID: "service.list", Noun: "service", Verb: "list",
			Title: "List services", Description: "List all tracked local services started across panes.",
			Tier: "atomic", Mode: "normal",
		},
		{
			ID: "service.stop", Noun: "service", Verb: "stop",
			Title: "Stop service", Description: "Terminate a tracked local service by PID and mark it stopped.",
			Tier: "atomic", Mode: "minor.service", DefaultKey: "x", ShortLabel: "stop svc",
			When:   "focusedKind==service",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "service", Required: true}},
		},
		{
			ID: "service.ask_stop", Noun: "service", Verb: "ask_stop",
			Title: "Ask agent to stop service", Description: "Send a message to the owning agent pane asking it to stop this running service.",
			Tier: "mid", Mode: "minor.service", DefaultKey: "X", ShortLabel: "ask stop",
			When:   "focusedKind==service",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "service", Required: true}},
		},
		{
			ID: "service.open", Noun: "service", Verb: "open",
			Title: "Open service URL", Description: "Open the running service URL in the system browser.",
			Tier: "atomic", Mode: "minor.service", DefaultKey: "o", ShortLabel: "open url",
			When:   "focusedKind==service",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "service", Required: true}},
		},
		{
			ID: "summary.refresh", Noun: "summary_report", Verb: "refresh",
			Title: "Refresh summary reports", Description: "Rebuild unread low-cognitive-load summary reports for panes and active items.",
			Tier: "mid", Mode: "normal",
			Params: []ParamSpec{{Name: "paneId", Type: "ref", TargetKind: "pane"}},
		},
		{
			ID: "summary.toggle_read", Noun: "summary_report", Verb: "toggle_read",
			Title: "Toggle summary read status", Description: "Mark summary report read (freezing it and marking included turns read) or unread.",
			Tier: "atomic", Mode: "minor.summary_report", DefaultKey: "U", ShortLabel: "toggle read",
			When:   "focusedKind==summary_report",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "summary_report", Required: true}},
		},
		{
			ID: "summary.mark_read", Noun: "summary_report", Verb: "mark_read",
			Title: "Mark summary read", Description: "Freeze this summary report as read and mark all included turns as read.",
			Tier: "atomic", Mode: "minor.summary_report", ShortLabel: "mark read",
			When:   "focusedKind==summary_report",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "summary_report", Required: true}},
		},
		{
			ID: "summary.dont_care", Noun: "summary_report", Verb: "dont_care",
			Title: "Mark summary type don't care", Description: "Exclude this item type (or specific source) from future status summary reports.",
			Tier: "atomic", Mode: "minor.summary_report", DefaultKey: "D", ShortLabel: "don't care",
			When: "focusedKind==summary_report",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "summary_report"},
				{Name: "sourceKind", Type: "string"},
				{Name: "sourceId", Type: "string"},
				{Name: "scope", Type: "string", Enum: []string{"type", "source"}, Default: "type"},
			},
		},
		{
			ID: "summary.care", Noun: "summary_report", Verb: "care",
			Title: "Re-enable summary type", Description: "Remove a type or source from the don't-care exclusion list.",
			Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "sourceKind", Type: "string", Required: true},
				{Name: "sourceId", Type: "string"},
				{Name: "scope", Type: "string", Enum: []string{"type", "source"}, Default: "type"},
			},
		},
		{
			ID: "today.sweep", Noun: "today", Verb: "sweep",
			Title: "Run Today progress sweep", Description: "Sweep unswept turns created/updated today once each and refresh Today task progress & checklists.",
			Tier: "mid", Mode: "normal", ShortLabel: "today sweep",
		},
		{
			ID: "today.open_page", Noun: "today", Verb: "page",
			Title: "Open Today page", Description: "Open the dedicated Today Mode page with daily task progress, checklists, and past-day history.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g y", ShortLabel: "today",
		},
		{
			ID: "today.open_modal", Noun: "today", Verb: "modal",
			Title: "Open Today modal", Description: "Open the reusable Today management modal to inspect Today items, browse past days, and roll over tasks.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g Y", ShortLabel: "today modal",
		},
		{
			ID: "ui.page.schedules", Noun: "ui", Verb: "schedules_page",
			Title: "Open Schedules & Monitor", Description: "Open the Schedules & Background Monitor page to manage recurring schedules and active background jobs.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g s", ShortLabel: "schedules",
		},
		{
			ID: "ui.page.files", Noun: "ui", Verb: "files_page",
			Title: "Open File Picker Prototypes", Description: "Open the Files page with five live-switchable file picker prototypes (Miller, Telescope, Tree, Commander, Grid) that carry directory, selection, marks, and filter state across switches.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g f", ShortLabel: "files",
		},
		{
			ID: "ui.page.replay", Noun: "ui", Verb: "replay_page",
			Title: "Open Replay Player & Editor", Description: "Open the Replay page with the dot-stepper prompt player, checklist editor, live terminal/agent target, auto-play on idle, and full output capture.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g R", ShortLabel: "replay",
		},
		{
			ID: "ui.page.activity", Noun: "ui", Verb: "activity_page",
			Title: "Open Activity & Background History", Description: "Open the unified reverse-chronological Activity timeline aggregating summary reports, pipeline runs, agent turns, and captured signals.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g x", ShortLabel: "activity",
		},
		{
			ID: "ui.page.prompts", Noun: "ui", Verb: "prompts_page",
			Title: "Open Saved Prompts page", Description: "Browse, edit, and run saved prompts and summarization templates.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g S", ShortLabel: "prompts",
		},
		{
			ID: "verb.list", Noun: "verb", Verb: "list", Title: "List Composed Verbs",
			Description: "List dynamic composed verb records", Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "includeDisabled", Type: "bool", Description: "Include disabled verbs"},
			},
		},
		{
			ID: "verb.create", Noun: "verb", Verb: "create", Title: "Create Composed Verb",
			Description: "Create or update a live composed verb record with validated steps", Tier: "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "actionId", Type: "string", Required: true, Description: "Canonical noun.verb action ID"},
				{Name: "title", Type: "string", Description: "Human title"},
				{Name: "description", Type: "string", Description: "Verb description"},
				{Name: "params", Type: "json", Description: "JSON array of ParamSpec definitions"},
				{Name: "steps", Type: "json", Required: true, Description: "JSON array of pipeline.StepSpec definitions"},
				{Name: "enabled", Type: "bool", Default: true, Description: "Expose live in MCP/CLI/Palette"},
			},
		},
		{
			ID: "verb.run", Noun: "verb", Verb: "run", Title: "Run Composed Verb",
			Description: "Execute a dynamic composed verb record through the unified step runner", Tier: "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "verb", Description: "Verb record ID or label"},
				{Name: "actionId", Type: "string", Description: "Verb actionId"},
				{Name: "args", Type: "json", Description: "JSON object of $args parameters"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Optional bound $task record"},
			},
		},
		{
			ID: "verb.validate", Noun: "verb", Verb: "validate", Title: "Validate Composed Verb",
			Description: "Validate steps and detect direct recursion cycles before running", Tier: "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "verb", Description: "Verb record ID"},
				{Name: "actionId", Type: "string", Description: "Verb actionId"},
				{Name: "steps", Type: "json", Description: "Optional inline JSON steps array to validate"},
			},
		},
		{
			ID: "rule.create_guided", Noun: "rule", Verb: "create_guided",
			Title: "Create transition rule (guided)", ShortLabel: "new rule",
			Description: "Open the guided picker flow (Noun -> Property -> Target Value -> Action) to create an opt-in property-transition rule, or pass fields directly.",
			Tier:        "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Description: "Rule display title"},
				{Name: "description", Type: "string", Description: "Human-readable description"},
				{Name: "targetKind", Type: "string", Description: "Target noun kind (e.g. task, lane, pr, question, or *)"},
				{Name: "property", Type: "string", Description: "Property name to watch (e.g. status, laneStatus, priority, or *)"},
				{Name: "fromValue", Type: "string", Description: "Optional previous value filter (empty or * matches any)"},
				{Name: "toValue", Type: "string", Description: "Target value (e.g. done, review, blocked, or *)"},
				{Name: "phase", Type: "string", Enum: []string{"after", "before"}, Default: "after", Description: "Run before or after the property mutation"},
				{Name: "action", Type: "string", Description: "Catalog action ID to execute when matched"},
				{Name: "actionArgs", Type: "json", Description: "JSON object of action arguments supporting $id, $kind, $property, $from, $to, $title"},
				{Name: "enabled", Type: "bool", Default: true, Description: "Whether the created rule is enabled"},
				{Name: "priority", Type: "int", Default: 50, Description: "Execution priority (higher runs first)"},
				{Name: "stopOnError", Type: "bool", Default: false, Description: "Stop subsequent rules (or abort before-phase transition) on error"},
			},
		},
		{
			ID: "rule.toggle", Noun: "rule", Verb: "toggle",
			Title: "Toggle transition rule", ShortLabel: "toggle rule",
			Description: "Enable or disable an opt-in property-transition rule record.",
			Tier:        "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "rule", Required: true, Description: "Rule record ID"},
				{Name: "enabled", Type: "bool", Description: "Optional explicit enabled state (omit to toggle)"},
			},
		},
		{
			ID: "rule.test", Noun: "rule", Verb: "test",
			Title: "Dry-run transition rule", ShortLabel: "test rule",
			Description: "Dry-run a property-transition rule against a sample transition without side effects and report match + expanded action args.",
			Tier:        "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "rule", Required: true, Description: "Rule record ID"},
				{Name: "kind", Type: "string", Description: "Sample record kind (defaults to rule targetKind)"},
				{Name: "recordId", Type: "string", Description: "Sample record ID (defaults to sample-1)"},
				{Name: "title", Type: "string", Description: "Sample record title"},
				{Name: "property", Type: "string", Description: "Sample property name (defaults to rule property)"},
				{Name: "fromValue", Type: "string", Description: "Sample previous value"},
				{Name: "toValue", Type: "string", Description: "Sample target value (defaults to rule toValue)"},
				{Name: "phase", Type: "string", Enum: []string{"after", "before"}, Description: "Sample transition phase (defaults to rule phase)"},
			},
		},
		{
			ID: "ui.page.pin", Noun: "ui", Verb: "pin_page",
			Title: "Pin or unpin page to top bar", Description: "Pin or unpin the active page (or specified page token) permanently in the top navigation bar so it never disappears.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g b", ShortLabel: "pin page",
			Params: []ParamSpec{{Name: "page", Type: "string", Description: "Optional page token (replay, files, today, schedules, or page:<id>; defaults to active page)"}},
		},
		{
			ID: "ui.page.pins", Noun: "ui", Verb: "pin_editor",
			Title: "Open Page Pin & Tailored Editors", Description: "Open the tailored Page Pin & Noun Editor to pin pages to the top bar and edit custom pages or noun records directly without going through Data or Show.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g e", ShortLabel: "page editor",
		},
		{
			ID: "ui.nav.back", Noun: "ui", Verb: "nav_back",
			Title: "Navigate history back", Description: "Jump back to the previous page and record in navigation history.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g <", ShortLabel: "nav back",
		},
		{
			ID: "ui.nav.forward", Noun: "ui", Verb: "nav_forward",
			Title: "Navigate history forward", Description: "Jump forward in navigation history.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g >", ShortLabel: "nav fwd",
		},
		{
			ID: "app.version", Noun: "app", Verb: "version",
			Title: "Show version", Description: "Display bright version, commit SHA, build date, and target platform.",
			Tier: "atomic", Mode: "normal",
		},
		{
			ID: "app.about", Noun: "app", Verb: "about",
			Title: "About bright", Description: "Display version, stale-install warning, daemon status, architecture summary, DB path, and installed agent CLIs.",
			Tier: "atomic", Mode: "normal", DefaultKey: "g A", ShortLabel: "about",
		},
		{
			ID: "app.upgrade", Noun: "app", Verb: "upgrade",
			Title: "Upgrade local bright instance", Description: "Restart outdated bright daemon without losing data, then close and relaunch the client on the installed version.",
			Tier: "high", Mode: "normal", DefaultKey: "g U", ShortLabel: "upgrade",
		},
		{
			ID: "app.send", Noun: "app", Verb: "send",
			Title: "Send keystrokes to app", Description: "Send keystrokes (named keys like enter, esc, tab, ctrl+k, g 3 or literal text) to the running bright TUI. When both text and keys are supplied, text is typed first then keys.",
			Tier: "atomic", Mode: "normal", ShortLabel: "send keys",
			Params: []ParamSpec{
				{Name: "keys", Type: "string", Description: "Named key tokens or space-separated chord sequence (e.g. 'g 3', 'j j enter', 'ctrl+k', 'esc')", Multiple: true},
				{Name: "text", Type: "string", Description: "Literal text characters to type verbatim into the running bright TUI"},
			},
		},

		// --- Provider Usage & External Integrations ---
		{
			ID: "usage.refresh", Noun: "usage", Verb: "refresh",
			Title: "Refresh provider usage", ShortLabel: "refresh usage",
			Description: "Collect local read-only session/quota metrics and Bright activity for Google, Anthropic, and OpenAI and update provider_usage records.",
			Tier:        "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "provider", Type: "string", Enum: []string{"google", "anthropic", "openai"}, Description: "Optional single provider to refresh (defaults to all enabled providers)"},
				{Name: "homeDir", Type: "string", Description: "Optional override for local home directory when reading CLI session logs"},
			},
		},
		{
			ID: "usage.summary", Noun: "usage", Verb: "summary",
			Title: "Provider usage summary", ShortLabel: "usage summary",
			Description: "Return the current usage breakdown across Google, Anthropic, and OpenAI with warning and exhausted highlights.",
			Tier:        "atomic", Mode: "normal",
			Params: []ParamSpec{
				{Name: "provider", Type: "string", Enum: []string{"google", "anthropic", "openai"}, Description: "Optional filter for a single provider"},
				{Name: "refresh", Type: "bool", Default: false, Description: "Refresh local usage collectors before building the summary"},
			},
		},
		{
			ID: "integration.check", Noun: "integration", Verb: "check",
			Title: "Check integrations", ShortLabel: "check integrations",
			Description: "Verify configured external integrations (env var presence without printing values, endpoint/MCP readiness) and update status and lastSyncAt.",
			Tier:        "mid", Mode: "normal",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "integration", Description: "Optional single integration record ID to check (omit to check all)"},
				{Name: "provider", Type: "string", Enum: []string{"runlayer", "slack", "github", "webhook", "custom"}, Description: "Optional filter by integration provider"},
			},
		},
	}
}
