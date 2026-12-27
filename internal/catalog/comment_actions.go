package catalog

// commentActions defines universal comment and threaded-reply actions attachable to any noun.
func commentActions() []ActionSpec {
	id := ParamSpec{Name: "id", Type: "ref", TargetKind: "comment", Required: true}
	return []ActionSpec{
		{
			ID: "comment.add", Noun: "comment", Verb: "add", Tier: "atomic", Mode: "normal",
			Title: "Add comment to any record", ShortLabel: "add comment",
			Description: "Attach a comment to a task or any other record. Comments on items related to a task automatically propagate a threaded comment link and unread status to that task.",
			Params: []ParamSpec{
				{Name: "body", Type: "string", Required: true, Description: "Comment text (Markdown supported; write files and URLs as [label](URL); for a local path take the URL that bright web url <path> prints)"},
				{Name: "title", Type: "string", Description: "Optional short title (defaults to first line of body)"},
				{Name: "targetKind", Type: "ref", TargetKind: "noun", Description: "Target noun kind (defaults to task when taskId is set)"},
				{Name: "targetId", Type: "ref", TargetKindFrom: "targetKind", Description: "Target record ID to comment on"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Optional task ID when commenting directly on a task"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Authoring pane ID (auto-filled from $BRIGHT_PANE_ID)"},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project ID"},
				{Name: "author", Type: "string", Description: "Author label (e.g. agent name or owner)"},
				{Name: "unread", Type: "bool", Default: true, Description: "Whether the comment starts unread (default true)"},
			},
		},
		{
			ID: "comment.reply", Noun: "comment", Verb: "reply", Tier: "mid", Mode: "minor.comment",
			DefaultKey: "r", ShortLabel: "reply comment", When: "focusedKind==comment",
			Title:       "Reply to a comment",
			Description: "Post a threaded reply to an existing comment and propagate unread threaded comment links to any tasks related to the thread.",
			Params: []ParamSpec{
				id,
				{Name: "body", Type: "string", Required: true, Description: "Reply text (Markdown supported; write files and URLs as [label](URL); for a local path take the URL that bright web url <path> prints)"},
				{Name: "author", Type: "string", Description: "Author label"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Authoring pane ID"},
				{Name: "unread", Type: "bool", Default: true, Description: "Whether the reply starts unread (default true)"},
			},
		},
		{
			ID: "comment.mark_read", Noun: "comment", Verb: "mark_read", Tier: "atomic", Mode: "minor.comment",
			DefaultKey: "R", ShortLabel: "mark read", When: "focusedKind==comment",
			Title:       "Mark comment read or unread",
			Description: "Update a comment's unread status (default marks read; pass --unread true to mark unread again).",
			Params: []ParamSpec{
				id,
				{Name: "unread", Type: "bool", Default: false, Description: "Set true to mark unread, false (default) to mark read"},
			},
		},
		{
			ID: "comment.list", Noun: "comment", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List comments for a record or task", ShortLabel: "list comments",
			Description: "List direct and threaded comments attached to a task or any target record.",
			Params: []ParamSpec{
				{Name: "targetKind", Type: "ref", TargetKind: "noun", Description: "Filter by target noun kind"},
				{Name: "targetId", Type: "ref", TargetKindFrom: "targetKind", Description: "Filter by target record ID"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Filter by direct and threaded comments on a task"},
				{Name: "unreadOnly", Type: "bool", Description: "Return only unread comments"},
			},
		},
	}
}
