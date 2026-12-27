package catalog

// tasksRenderActions defines Tasks page rendering toggles: inline notes expansion,
// synchronized 40-color gradient speed/opt-out, and right-pane full body mode.
func tasksRenderActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "task.toggle_notes", Surface: WindowWithBackendFallback, Noun: "task", Verb: "toggle_notes", Tier: "atomic", Mode: "minor.task",
			DefaultKey: "z n", ShortLabel: "toggle notes", When: "focusedKind==task",
			Title:       "Toggle inline task notes",
			Description: "Expand or collapse a task's notes inline on the Tasks list (or toggle the global ui.tasks_inline_notes default with --global).",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "task", Description: "Task ID to toggle inline notes for"},
				{Name: "global", Type: "bool", Description: "Toggle the global ui.tasks_inline_notes default setting instead of one task"},
			},
		},
		{
			ID: "task.toggle_gradient_speed", Noun: "task", Verb: "toggle_gradient_speed", Tier: "atomic", Mode: "minor.task",
			DefaultKey: "z g", ShortLabel: "gradient speed", When: "focusedKind==task",
			Title:       "Toggle running-agent gradient speed",
			Description: "Switch the Tasks running-agent 40-color gradient between every-frame autoincrement (frame) and 0.5-second tick steps (half_sec).",
			Params: []ParamSpec{
				{Name: "speed", Type: "string", Enum: []string{"frame", "half_sec"}, Description: "Explicit speed mode (omit to toggle)"},
			},
		},
		{
			ID: "task.toggle_gradient", Noun: "task", Verb: "toggle_gradient", Tier: "atomic", Mode: "normal",
			ShortLabel: "toggle gradient", When: "page==tasks",
			Title:       "Toggle running-agent gradient animation",
			Description: "Enable or disable the synchronized 40-color running-agent gradient animation on Tasks (ui.tasks_running_gradient).",
			Params: []ParamSpec{
				{Name: "enabled", Type: "bool", Description: "Explicit boolean state (omit to toggle)"},
			},
		},
		{
			ID: "task.toggle_detail_right", Noun: "task", Verb: "toggle_detail_right", Tier: "atomic", Mode: "normal",
			ShortLabel: "right-pane body", When: "page==tasks",
			Title:       "Toggle right-pane full body mode",
			Description: "Keep the left Tasks tree compact and render full title and body in the right pane (ui.tasks_detail_right).",
			Params: []ParamSpec{
				{Name: "enabled", Type: "bool", Description: "Explicit boolean state (omit to toggle)"},
			},
		},
	}
}
