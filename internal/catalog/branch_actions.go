package catalog

// branchActions are what git does the same way every time.
func branchActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "branch.check_clash", Noun: "branch", Verb: "check_clash", Tier: "atomic", Mode: "normal",
			Title: "Check branches for clashes", ShortLabel: "check clashes",
			Description: "Say which branches clash with the base or with each other. In memory only.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branches", Type: "string", Required: true, Description: "Branches, separated by commas"},
				{Name: "commits", Type: "string", KeepEmpty: true, Description: "The exact commit of each branch, in the same order. Without it the newest ones; given and empty is refused"},
			},
		},
		{
			ID: "branch.merge_set", Noun: "branch", Verb: "merge_set", Tier: "atomic", Mode: "normal",
			Title: "Merge branches together", ShortLabel: "merge together",
			Description: "Merge branches one after the other in a folder of its own, and say which one clashed. One that is given with its commit, and is gone or was made anew since, is left out the same way, with the reason. The answer is merged, nothing_new when the base has all of it already, or none.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branches", Type: "string", Required: true, Description: "Branches, separated by commas"},
				{Name: "commits", Type: "string", KeepEmpty: true, Description: "The exact commit of each branch, in the same order. Without it the newest ones; given and empty is refused"},
				{Name: "into", Type: "string", Description: "The folder (default: a new one). One that this action made earlier is made again, but not while the run that has it goes on"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "The run that the folder is for (default: the one that calls)"},
			},
		},
		{
			ID: "branch.bring_in", Noun: "branch", Verb: "bring_in", Tier: "atomic", Mode: "normal",
			Title: "Bring one branch into another", ShortLabel: "bring in",
			Description: "Merge a branch into the one of a folder and mark the places that clash. With finish: make the commit, refused while a mark is left.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "from", Type: "string", Description: "Default: the main branch of the repo"},
				{Name: "finish", Type: "bool", Default: false},
			},
		},
		{
			ID: "branch.touches", Noun: "branch", Verb: "touches", Tier: "atomic", Mode: "normal",
			Title: "Which of these files a branch changes", ShortLabel: "touches",
			Description: "Say which files of a list a branch changes.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branch", Type: "string", Description: "The branch, or branch:commit for an exact commit (default: what the folder is at)"},
				{Name: "files", Type: "string", Required: true, Description: "Files, folders and patterns such as docs/*.json, separated by commas"},
			},
		},
		{
			ID: "branch.next_tag", Noun: "branch", Verb: "next_tag", Tier: "atomic", Mode: "normal",
			Title: "The next number", ShortLabel: "next number",
			Description: "Say the version after the newest tag.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "part", Type: "string", Enum: []string{"patch", "minor", "major"}, Default: "patch"},
				{Name: "prefix", Type: "string", Default: "v"},
			},
		},
		{
			ID: "branch.push", Noun: "branch", Verb: "push", Tier: "atomic", Mode: "normal", Sends: true,
			Title: "Push branches and tags", ShortLabel: "push",
			Description: "Push branches and tags, all of them or none. Refused when a file in the folder was changed since the commit, or when an entry that the run took from a queue and that would go along was given back. From then on none of them can be given back. A git command that takes longer than 5 minutes is stopped.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "branches", Type: "string", Description: "Branches, separated by commas; from:to pushes to another name"},
				{Name: "commit", Type: "string", Required: true, Description: "The commit that is to go out, as branch.merge_set gave it. Nothing goes when the folder or a branch stands at another one"},
				{Name: "tag", Type: "string", Description: "A new tag at that commit. One that is there already at this commit is fine"},
				{Name: "message", Type: "string", Description: "The text of the tag"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "The run that took what goes out from a queue (default: the one that calls)"},
			},
		},
		{
			ID: "branch.find_breaking", Noun: "branch", Verb: "find_breaking", Tier: "atomic", Mode: "normal",
			Title: "Which branch breaks it", ShortLabel: "find breaking",
			Description: "Run a command with each branch alone, and say with which one it fails. The answer is found, none, or on_top when it fails only with the commit onTop.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branches", Type: "string", Required: true, Description: "Branches, separated by commas"},
				{Name: "commits", Type: "string", KeepEmpty: true, Description: "The exact commit of each branch, in the same order. Without it the newest ones; given and empty is refused"},
				{Name: "onTop", Type: "string", Description: "A commit that was made on all of them together and belongs to no branch. It is tried last, when all pass without it"},
				{Name: "command", Type: "string", Required: true, Description: "It runs in a folder with the branches, also named in MERGED_FOLDER. BASE_FOLDER has the base alone: take a script that judges the branches from there"},
				{Name: "minutes", Type: "int", Default: 30, Description: "How long one try may take. One that takes longer is stopped, and no branch is blamed for it"},
			},
		},
		{
			ID: "worktree.cleanup_merged", Noun: "worktree", Verb: "cleanup_merged", Tier: "high", Mode: "normal", Sends: true, Destructive: true,
			Title: "Clean up after branches that went out", ShortLabel: "clean up merged",
			Description: "Remove branches that are in the main branch: the folder, the branch here and the one on the remote. Only the named ones. One stays, and the answer says why, when something in its folder is not committed, somebody works there, a pane is open in it, or it has a commit that did not go out. Files that git ignores are copied first, for 7 days, and the notes say where; what a program can make again is not. Calling it again does the rest.",
			Params: []ParamSpec{
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "branches", Type: "string", Required: true, Description: "The branches that went out, separated by commas"},
				{Name: "commits", Type: "string", KeepEmpty: true, Description: "The commit of each that went out, in the same order: a branch that stands anywhere else stays. Without them a branch with no commit of its own stays too"},
				{Name: "folder", Type: "dir", Description: "The folder that branch.merge_set made for them, when it is to go too"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "The run that has that folder (default: the one that calls)"},
			},
		},
	}
}
