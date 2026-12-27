package store

import "bright/internal/domain"

// commentNoun defines the first-class universal `comment` noun that can be attached to any
// record (tasks, documents, PRs, lanes, panes, decisions, other comments, etc.) and tracks
// direct vs threaded task relationships and unread state.
func commentNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "comment",
		LabelProp:   "title",
		Plural:      "Comments",
		Icon:        "❞",
		Color:       "cyan",
		Description: "Universal comments and threaded replies attachable to any record; replies and comments on task-related items propagate unread indicators to the task.",
		MinorMode:   "minor.comment",
		Columns:     []string{"title", "targetKind", "targetId", "relationScope", "unread", "author"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "body", Type: domain.PropText},
			{Name: "author", Type: domain.PropString},
			{Name: "authorPaneId", Label: "Author Pane", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "targetKind", Label: "Target Noun", Type: domain.PropRef, TargetKind: "noun"},
			{Name: "targetId", Label: "Target Record", Type: domain.PropString},
			{Name: "parentCommentId", Label: "Reply To", Type: domain.PropRef, TargetKind: "comment"},
			{Name: "taskId", Label: "Task", Type: domain.PropRef, TargetKind: "task"},
			{Name: "projectId", Label: "Project", Type: domain.PropRef, TargetKind: "project"},
			{
				Name:        "relationScope",
				Label:       "Task Relation",
				Type:        domain.PropEnum,
				Options:     []string{"direct", "threaded"},
				Default:     "direct",
				Description: "direct: attached directly to a task. threaded: reply to a comment or attached to a record related to a task.",
			},
			{Name: "unread", Label: "Unread", Type: domain.PropBool, Default: true},
		},
	}
}

func withCommentMode(modes map[string]map[string]any) map[string]map[string]any {
	modes["minor.comment"] = map[string]any{
		"title":       "Comment Mode",
		"targetKind":  "comment",
		"enabled":     true,
		"priority":    70,
		"description": "Comment actions: reply in thread, toggle read/unread status.",
	}
	return modes
}
