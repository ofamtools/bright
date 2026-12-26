package catalog

// branchActions are what git does the same way every time.
func branchActions() []ActionSpec {
	return notBuilt([]ActionSpec{
		{
			ID: "branch.check_clash", Noun: "branch", Verb: "check_clash", Tier: "atomic", Mode: "normal", Answers: true,
			Title: "Check branches for clashes", ShortLabel: "check clashes",
			Description: "Say which branches clash with the base or with each other. In memory only.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branches", Type: "string", Required: true, Description: "Branches, separated by commas"},
			},
		},
		{
			ID: "branch.merge_set", Noun: "branch", Verb: "merge_set", Tier: "atomic", Mode: "normal",
			Title: "Merge branches together", ShortLabel: "merge together",
			Description: "Merge branches one after the other in a folder of its own, and say which one clashed.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branches", Type: "string", Required: true, Description: "Branches, separated by commas"},
				{Name: "into", Type: "string", Description: "The folder (default: one of its own)"},
			},
		},
		{
			ID: "branch.bring_in", Noun: "branch", Verb: "bring_in", Tier: "atomic", Mode: "normal",
			Title: "Bring one branch into another", ShortLabel: "bring in",
			Description: "Merge a branch into the one of a folder and mark the places that clash. With finish: make the commit, refused while a mark is left.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "from", Type: "string", Description: "Default: the main branch of the repo"},
				{Name: "finish", Type: "bool", Default: false},
			},
		},
		{
			ID: "branch.touches", Noun: "branch", Verb: "touches", Tier: "atomic", Mode: "normal", Answers: true,
			Title: "Which of these files a branch changes", ShortLabel: "touches",
			Description: "Say which files of a list a branch changes.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branch", Type: "string"},
				{Name: "files", Type: "string", Required: true, Description: "Files and folders, separated by commas"},
			},
		},
		{
			ID: "branch.next_tag", Noun: "branch", Verb: "next_tag", Tier: "atomic", Mode: "normal", Answers: true,
			Title: "The next number", ShortLabel: "next number",
			Description: "Say the version after the newest tag.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "part", Type: "string", Enum: []string{"patch", "minor", "major"}, Default: "patch"},
				{Name: "prefix", Type: "string", Default: "v"},
			},
		},
		{
			ID: "branch.push", Noun: "branch", Verb: "push", Tier: "atomic", Mode: "normal", Sends: true,
			Title: "Push branches and tags", ShortLabel: "push",
			Description: "Push branches and tags, all of them or none.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "branches", Type: "string", Description: "Branches, separated by commas; from:to pushes to another name"},
				{Name: "tag", Type: "string", Description: "A new tag at the commit of the folder"},
				{Name: "message", Type: "string", Description: "The text of the tag"},
			},
		},
		{
			ID: "branch.find_breaking", Noun: "branch", Verb: "find_breaking", Tier: "atomic", Mode: "normal", Answers: true,
			Title: "Which branch breaks it", ShortLabel: "find breaking",
			Description: "Run a command with each branch alone, and say with which one it fails.",
			Params: []ParamSpec{
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "base", Type: "string", Description: "The branch they go on (default: the main branch of the repo)"},
				{Name: "branches", Type: "string", Required: true, Description: "Branches, separated by commas"},
				{Name: "command", Type: "string", Required: true},
			},
		},
	})
}
