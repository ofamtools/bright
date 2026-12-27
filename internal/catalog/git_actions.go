package catalog

// gitActions are the actions of automatic repo and worktree tracking.
func gitActions() []ActionSpec {
	linkParams := []ParamSpec{
		{Name: "id", Type: "ref", TargetKind: "worktree", Required: true, Description: "Worktree"},
		{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Task"},
		{Name: "laneId", Type: "ref", TargetKind: "lane", Description: "Lane"},
		{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Pane"},
	}
	return []ActionSpec{
		{
			ID: "repo.sync", Noun: "repo", Verb: "sync", Tier: "atomic", Mode: "normal",
			Title: "Sync git repo", ShortLabel: "sync repo",
			Description: "Read a repo's worktrees and merge state from git now and list them. Without a repo or path, sync every tracked repo.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "repo", Description: "Tracked repo"},
				{Name: "path", Type: "dir", Description: "A folder in the repo; starts tracking it if it is new"},
			},
		},
		{
			ID: "repo.move_on", Noun: "repo", Verb: "move_on", Tier: "atomic", Mode: "normal",
			Title: "Move the main folder on", ShortLabel: "move on",
			Description: "Take the main folder of a repo to the main branch of origin, as it was last fetched. What is not saved there stays; when it is in the way, nothing changes, and the answer says why.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "repo", Description: "Tracked repo"},
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
			},
		},
		{
			ID: "worktree.link", Noun: "worktree", Verb: "link", Tier: "atomic", Mode: "minor.worktree",
			Title: "Link worktree", ShortLabel: "link worktree", When: "focusedKind==worktree",
			Description: "Link a worktree to a task, a lane or a pane. A worktree can have many of each.",
			Params:      linkParams,
		},
		{
			ID: "worktree.unlink", Noun: "worktree", Verb: "unlink", Tier: "atomic", Mode: "minor.worktree",
			Title: "Unlink worktree", ShortLabel: "unlink worktree", When: "focusedKind==worktree",
			Description: "Remove the link between a worktree and a task, a lane or a pane. Automatic tracking does not add it again.",
			Params:      linkParams,
		},
	}
}
