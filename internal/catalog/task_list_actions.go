package catalog

// taskListActions move the Tasks page between the root tasks and one opened task, with the
// setting ui.tasks_list = roots.
func taskListActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "task.open_list", Surface: WindowOnly, Noun: "task", Verb: "open_list", Single: true,
			Title: "Open a task's own list", Description: "Show one root task with all of its tasks in the place of the root tasks (setting ui.tasks_list = roots). A deeper task opens its root task, with the cursor on it.",
			Tier: "atomic", Mode: "normal", ShortLabel: "open its tasks", When: "page==tasks",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "task", Description: "The task to open; the focused one without it"}},
		},
		{
			ID: "task.leave_list", Surface: WindowOnly, Noun: "task", Verb: "leave_list",
			Title: "Back to all root tasks", Description: "Leave the opened task and show the root tasks again, where they were left (setting ui.tasks_list = roots).",
			Tier: "atomic", Mode: "normal", ShortLabel: "all tasks", When: "page==tasks",
		},
	}
}

// pasteParams say what is pasted, and where among the tasks.
func pasteParams() []ParamSpec {
	return []ParamSpec{
		{Name: "kind", Type: "ref", TargetKind: "noun"},
		{Name: "id", Type: "ref", TargetKindFrom: "kind"},
		{Name: "afterId", Type: "ref", TargetKind: "task", Description: "Optional task ID to insert the pasted task directly after"},
		{Name: "parentId", Type: "ref", TargetKind: "task", Description: "Optional task ID to insert the pasted task into, as its first subtask"},
		{Name: "text", Type: "string", Description: "Optional text to paste as a new task"},
	}
}
