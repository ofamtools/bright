package catalog

// commitActions answer what lies between two commits: the same facts as the Branches page.
func commitActions() []ActionSpec {
	path := ParamSpec{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in). It says whose HEAD is meant"}
	return []ActionSpec{
		{
			ID: "commit.list", Answers: true, Noun: "commit", Verb: "list", Tier: "atomic", Mode: "normal",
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
			ID: "commit.compare", Answers: true, Noun: "commit", Verb: "compare", Tier: "atomic", Mode: "normal",
			Title: "Compare a branch", ShortLabel: "compare branch",
			Description: "Count what a branch has since its fork point, and what it has more and less than main and origin/main. The setting branches.comparisons says what it is compared with. It changes nothing.",
			Params: []ParamSpec{
				{Name: "branch", Type: "string", Description: "The branch (default: the one of the folder)"},
				path,
			},
		},
	}
}
