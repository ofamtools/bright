package store

// tasksRenderSettings defines configurable opt-in/opt-out settings for Tasks rendering:
// notes gutter/inline/hub display, universal comment unread gutter, synchronized 40-color
// running-agent gradient animation, and Tasks modal height.
func tasksRenderSettings() map[string]map[string]any {
	return map[string]map[string]any{
		"ui.tasks_notes_gutter": {
			"title":       "Tasks Notes Gutter Indicator",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show a subtle note glyph on Tasks list rows when a task has non-empty notes.",
		},
		"ui.tasks_inline_notes": {
			"title":       "Expand Task Notes Inline",
			"value":       false,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Expand non-empty task notes inline below rows in the Tasks list by default (toggle per task with z n).",
		},
		"ui.tasks_hub_notes": {
			"title":       "Show Task Notes in Hub Overview",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Display a task's notes in the right-hand Task Hub details/overview header and drawer.",
		},
		"ui.tasks_comment_gutter": {
			"title":       "Tasks Comment Unread Gutter",
			"value":       true,
			"valueType":   "bool",
			"category":    "ui",
			"description": "Show the comment noun's glyph in a task's gutter colored by aggregate unread status across direct and threaded comments.",
		},
		"ui.tasks_running_gradient": {
			"title":       "Tasks Running-Agent Gradient Animation",
			"value":       true,
			"valueType":   "bool",
			"category":    "appearance",
			"description": "Animate text of tasks with a running agent pane using a synchronized 40-color column-locked gradient.",
		},
		"ui.tasks_gradient_speed": {
			"title":       "Tasks Gradient Stepping Speed",
			"value":       "frame",
			"valueType":   "enum",
			"options":     []string{"frame", "half_sec"},
			"category":    "appearance",
			"description": "How fast the running-agent gradient steps: frame (every render frame) or half_sec (once every 0.5 seconds; toggle with z g).",
		},
		"ui.tasks_modal_height_pct": {
			"title":       "Tasks Modal Height (%)",
			"value":       86,
			"valueType":   "int",
			"category":    "ui",
			"description": "Height percentage of the Tasks modal (50-95).",
		},
	}
}
