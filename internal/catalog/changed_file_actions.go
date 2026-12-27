package catalog

// changedFileActions list files that changed, for agents and for the lists on the screen. A source
// names which list it is.
func changedFileActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "changed_file.list", Noun: "changed_file", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List dirty files", ShortLabel: "list dirty files",
			Description: "List the dirty files (unsaved: not saved in a commit), and the commits that are not pushed: the same facts as the Dirty page. Without parameters: all worktrees. Who changed a file is a guess from times, and says how sure it is. It changes nothing.",
			Params: []ParamSpec{
				{Name: "source", Type: "string", Description: "One list by its name: dirty:<worktree ID>, commit:<commit>, or compare:<from>..<to> for what the second one changed since they parted"},
				{Name: "path", Type: "dir", Description: "A folder in the worktree to list, or in the repo that the commits of the source are in"},
				{Name: "worktreeId", Type: "ref", TargetKind: "worktree", Description: "Only this worktree"},
				{Name: "repoId", Type: "ref", TargetKind: "repo", Description: "Only the worktrees of this repo"},
				{Name: "laneId", Type: "ref", TargetKind: "lane", Description: "Only the worktrees of this lane"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Only the worktrees of this task"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Only what this pane can have changed"},
				{Name: "nobody", Type: "bool", Default: false, Description: "Only worktrees that no open pane uses"},
			},
		},
		{
			ID: "changed_file.diff", Noun: "changed_file", Verb: "diff", Tier: "atomic", Mode: "normal",
			Title: "Show what changed in a file", ShortLabel: "show diff",
			Description: "Show what is different in one file of such a list. It changes nothing.",
			Params: []ParamSpec{
				{Name: "file", Type: "string", Required: true, Description: "The file, from the top folder of the repo"},
				{Name: "source", Type: "string", Description: "The list it is in, as changed_file.list names it (default: the worktree of the folder)"},
				{Name: "path", Type: "dir", Description: "A folder in the worktree (default: the folder you are in)"},
			},
		},
		{
			ID: "ui.files.diff", Surface: WindowOnly, Noun: "ui", Verb: "files_diff", Tier: "atomic", Mode: "normal",
			Title: "Open the diff of a file", ShortLabel: "open diff",
			Description: "Open a file of a list of changed files with its diff, beside the other files of the list.",
			Params: []ParamSpec{
				{Name: "source", Type: "string", Required: true, Description: "The list, such as dirty:<worktree ID>"},
				{Name: "file", Type: "string", Description: "The file to start on, from the top folder of the repo"},
			},
		},
		{
			ID: "ui.files.copy_path", Surface: WindowOnly, Noun: "ui", Verb: "files_copy_path", Tier: "atomic", Mode: "normal", DefaultKey: "y p", When: "changedFile==true",
			Title: "Copy the path of the file", ShortLabel: "copy path",
			Description: "Copy the full path of the changed file with the cursor.",
		},
		{
			ID: "ui.files.copy_paths", Surface: WindowOnly, Noun: "ui", Verb: "files_copy_paths", Tier: "atomic", Mode: "normal", DefaultKey: "y P", When: "changedFile==true",
			Title: "Copy the paths of all files here", ShortLabel: "copy all paths",
			Description: "Copy the full paths of all changed files that are listed, one on each line.",
		},
	}
}
