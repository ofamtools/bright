package catalog

// taskMoveActions expose task reordering, shoving, top/bottom/done moves, and
// tree reparenting across TUI keybindings, actions menu, CLI, and MCP.
func taskMoveActions() []ActionSpec {
	taskID := ParamSpec{Name: "id", Type: "ref", TargetKind: "task", Required: true}
	return []ActionSpec{
		{
			ID: "task.move_up", Noun: "task", Verb: "move_up", Single: true,
			Title: "Move task up", ShortLabel: "move up",
			Description: "Shove a task up one position among its siblings (within its active or done section).",
			Tier:        "atomic", Mode: "minor.task", DefaultKey: "K",
			When: "focusedKind==task",
			Params: []ParamSpec{
				taskID,
				{Name: "beforeId", Type: "ref", TargetKind: "task", Description: "Optional visible sibling to move before."},
				{Name: "count", Type: "int", Default: 1, Description: "Positions to move up."},
			},
		},
		{
			ID: "task.move_down", Noun: "task", Verb: "move_down", Single: true,
			Title: "Move task down", ShortLabel: "move down",
			Description: "Shove a task down one position among its siblings (within its active or done section).",
			Tier:        "atomic", Mode: "minor.task", DefaultKey: "J",
			When: "focusedKind==task",
			Params: []ParamSpec{
				taskID,
				{Name: "afterId", Type: "ref", TargetKind: "task", Description: "Optional visible sibling to move after."},
				{Name: "count", Type: "int", Default: 1, Description: "Positions to move down."},
			},
		},
		{
			ID: "task.move_top", Noun: "task", Verb: "move_top", Single: true,
			Title: "Move task to top", ShortLabel: "move to top",
			Description: "Move a task to the very top of its sibling list.",
			Tier:        "atomic", Mode: "minor.task",
			When:   "focusedKind==task",
			Params: []ParamSpec{taskID},
		},
		{
			ID: "task.move_bottom", Noun: "task", Verb: "move_bottom", Single: true,
			Title: "Move task to bottom (before done)", ShortLabel: "move to bottom",
			Description: "Move a task to the bottom of active siblings, right before the Done list.",
			Tier:        "atomic", Mode: "minor.task",
			When:   "focusedKind==task",
			Params: []ParamSpec{taskID},
		},
		{
			ID: "task.move_done", Noun: "task", Verb: "move_done", Single: true,
			Title: "Move task to done list", ShortLabel: "move to done",
			Description: "Mark a task and all of its descendant subtasks done and place it in the Done list.",
			Tier:        "mid", Mode: "minor.task", DefaultKey: "D",
			When: "focusedKind==task",
			Params: []ParamSpec{
				taskID,
				{Name: "cascadeSubtasks", Type: "bool", Default: true, Description: "Also mark all recursive subtasks done."},
			},
		},
		{
			ID: "task.move", Noun: "task", Verb: "move", Single: true,
			Title: "Move task in tree", ShortLabel: "move in tree",
			Description: "Move or reparent a task in the tree (to another parent, top level, before/after a task, or up/down/top/bottom/done). Opens a picker when no destination is supplied.",
			Tier:        "mid", Mode: "minor.task", DefaultKey: "alt+m",
			When: "focusedKind==task",
			Params: []ParamSpec{
				taskID,
				{Name: "parentId", Type: "ref", TargetKind: "task", Description: "Target parent task to nest under."},
				{Name: "toRoot", Type: "bool", Description: "Move task to top level with no parent."},
				{Name: "position", Type: "enum", Enum: []string{"up", "down", "top", "bottom", "done"}, Description: "Shortcut position: up, down, top, bottom, or done."},
				{Name: "beforeId", Type: "ref", TargetKind: "task", Description: "Place immediately before this task (adopts its parent)."},
				{Name: "afterId", Type: "ref", TargetKind: "task", Description: "Place immediately after this task (adopts its parent)."},
			},
		},
	}
}
