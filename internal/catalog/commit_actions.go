package catalog

// commitActions answer what lies between two commits: the same facts as the Branches page.
func commitActions() []ActionSpec {
	path := ParamSpec{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in). It says whose HEAD is meant"}
	return []ActionSpec{
		{
			ID: "ui.page.branches", Surface: WindowOnly, Noun: "ui", Verb: "page_branches", Tier: "atomic", Mode: "normal", DefaultKey: "g G",
			Title: "Open Branches", ShortLabel: "branches",
			Description: "Open the Branches page: the commits of a repo as lines of dots, one line for each branch. Walk along them, put a pin on two commits, or compare a branch, and see the commits and the files between. It only reads. Without parameters it shows the repo of what has the focus.",
			Params: []ParamSpec{
				{Name: "repoId", Type: "ref", TargetKind: "repo", Description: "The repo to show"},
				{Name: "path", Type: "dir", Description: "A folder in the repo or in one of its worktrees: it starts at the last commit there"},
			},
		},
		{
			ID: "ui.branches.step_repo", Surface: WindowOnly, Noun: "ui", Verb: "branches_step_repo", Tier: "atomic", Mode: "normal",
			Title: "Show the next repo on Branches", ShortLabel: "next repo",
			Description: "Show the commits of the next repo on the Branches page, or of the one before with step -1.",
			Params:      []ParamSpec{{Name: "step", Type: "int", Default: 1, Description: "1 for the next, -1 for the one before"}},
		},
		{
			ID: "ui.branches.copy_command", Surface: WindowOnly, Noun: "ui", Verb: "branches_copy_command", Tier: "atomic", Mode: "normal", DefaultKey: "y g", When: "page==branches",
			Title: "Copy the range as a git command", ShortLabel: "copy git command",
			Description: "Copy the git command that lists the files of the commit or the range on the Branches page.",
		},
		{
			ID: "ui.branches.copy_files", Surface: WindowOnly, Noun: "ui", Verb: "branches_copy_files", Tier: "atomic", Mode: "normal", DefaultKey: "y f", When: "page==branches",
			Title: "Copy the names of the files of the range", ShortLabel: "copy file names",
			Description: "Copy the names of the files of the commit or the range on the Branches page, one on each line.",
		},
		{
			ID: "commit.list", Noun: "commit", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List the commits of a range", ShortLabel: "list commits",
			Description: "List the commits that one point has and another lacks, the newest first. Without parameters: all that this branch did since its fork point. The commit you start from is not in it, as in git. For the files of the same range, give the source of the answer to changed_file.list. It changes nothing.",
			Params: []ParamSpec{
				{Name: "from", Type: "string", Default: "fork point", Description: "Where the range starts: fork point, main, origin/main, remote (this branch as its remote has it), or a branch, tag or commit"},
				{Name: "to", Type: "string", Default: "HEAD", Description: "Where it ends: the same words, or HEAD"},
				path,
				{Name: "limit", Type: "int", Default: 200, Description: "How many commits to list; 0 lists all"},
			},
		},
		{
			ID: "commit.compare", Noun: "commit", Verb: "compare", Tier: "atomic", Mode: "normal",
			Title: "Compare a branch", ShortLabel: "compare branch",
			Description: "Count what a branch has since its fork point, and what it has more and less than main and origin/main. The setting branches.comparisons says what it is compared with. It changes nothing.",
			Params: []ParamSpec{
				{Name: "branch", Type: "string", Description: "The branch (default: the one of the folder)"},
				path,
			},
		},
	}
}
