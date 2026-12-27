package catalog

// coordinationActions show and tell who works on what in a repo. The entries are lanes.
func coordinationActions() []ActionSpec {
	path := ParamSpec{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"}
	pane := ParamSpec{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Pane that this is about (default: $BRIGHT_PANE_ID)"}
	lane := ParamSpec{Name: "laneId", Type: "ref", TargetKind: "lane", Description: "Lane that this is about (default: your open lane in this worktree)"}
	files := ParamSpec{Name: "files", Type: "string", Description: "Files and folders you are going to change, separated by commas; none clears it"}
	return []ActionSpec{
		{
			ID: "coordination.check", Noun: "coordination", Verb: "check", Tier: "atomic", Mode: "normal",
			Title: "Check Coordination", ShortLabel: "check",
			Description: "Show who works on what in this repo, which files overlap and who has the release turn. Run it before your first code change and before a release. It changes nothing.",
			Params: []ParamSpec{
				path, pane,
				{Name: "files", Type: "string", Description: "Files and folders you want to change, separated by commas: says who already touches them"},
			},
		},
		{
			ID: "coordination.report", Noun: "coordination", Verb: "report", Tier: "atomic", Mode: "normal",
			Title: "Report your work", ShortLabel: "report",
			Description: "Tell the other agents what you work on: creates or updates your lane and answers with the overlaps. Run it again when the status or the files change. Never put secrets in it.",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Description: "What you work on, in a few words (needed the first time)"},
				{Name: "status", Type: "string", Enum: []string{"planned", "running", "review", "blocked"}, Description: "Lane status (the first time: running); review means ready to merge or release"},
				{Name: "summary", Type: "string", Description: "One or two sentences that others need to know"},
				files,
				{Name: "waitingFor", Type: "string", Description: "What or whom you wait for; none clears it"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Task (default: the task of your pane)"},
				lane, path, pane,
				{Name: "new", Type: "bool", Default: false, Description: "Start a new lane, even when you have an open one here"},
			},
		},
		{
			ID: "coordination.done", Noun: "coordination", Verb: "done", Tier: "atomic", Mode: "normal",
			Title: "Report your work done", ShortLabel: "report done",
			Description: "Close your lane, so others see that the work is finished.",
			Params: []ParamSpec{
				{Name: "status", Type: "string", Enum: []string{"done", "merged", "parked", "cancelled"}, Default: "done", Description: "How it ended"},
				{Name: "summary", Type: "string", Description: "What came out of it"},
				lane, path, pane,
			},
		},
		{
			ID: "coordination.claim_release", Noun: "coordination", Verb: "claim_release", Tier: "atomic", Mode: "normal",
			Title: "Take the release turn", ShortLabel: "take release turn",
			Description: "Take the one release turn of this repo. When another pane has it, this fails and says who.",
			Params: []ParamSpec{
				{Name: "version", Type: "string", Description: "The version you are going to release"},
				path, pane,
			},
		},
		{
			ID: "coordination.release_done", Noun: "coordination", Verb: "release_done", Tier: "atomic", Mode: "normal",
			Title: "Give the release turn back", ShortLabel: "give back release turn",
			Description: "Give the release turn back after a release, or when you do not release after all.",
			Params:      []ParamSpec{path, pane},
		},
		{
			ID: "coordination.free_release", Noun: "coordination", Verb: "free_release", Tier: "atomic", Mode: "normal",
			Title: "Free a left release turn", ShortLabel: "free release turn",
			Description: "Free the release turn of a pane that is closed, or that has had it for over 45 minutes.",
			Params:      []ParamSpec{path},
		},
		{
			ID: "ui.page.coordination", Surface: WindowOnly, Noun: "ui", Verb: "page_coordination", Tier: "atomic", Mode: "normal", DefaultKey: "g u",
			Title: "Open Work", ShortLabel: "work",
			Description: "Open the Work page on its first tab, Coordination: who works on what in each repo, overlapping files and the release turn. Further tabs: Worktrees and Repos.",
		},
		{
			ID: "ui.page.dirty", Surface: WindowOnly, Noun: "ui", Verb: "page_dirty", Tier: "atomic", Mode: "normal", DefaultKey: "g ~",
			Title: "Open dirty files", ShortLabel: "dirty files",
			Description: "Open the Dirty page: unsaved work, the files of all worktrees that are not saved in a commit, who changed them as far as that is known, and what is lost if the folder goes. It only reads.",
			Params: []ParamSpec{
				{Name: "worktreeId", Type: "ref", TargetKind: "worktree", Description: "Show this worktree alone, with the diff"},
				{Name: "file", Type: "string", Description: "File in it to start on, from the top folder of the repo"},
			},
		},
		{
			ID: "ui.page.worktrees", Surface: WindowOnly, Noun: "ui", Verb: "page_worktrees", Tier: "atomic", Mode: "normal",
			Title: "Open Worktrees", ShortLabel: "worktrees",
			Description: "Open the Worktrees page: every branch and folder, who works in it, and what is not committed, not merged or not finished.",
		},
		{
			ID: "ui.page.repos", Surface: WindowOnly, Noun: "ui", Verb: "page_repos", Tier: "atomic", Mode: "normal",
			Title: "Open Repos", ShortLabel: "repos",
			Description: "Open the Repos page: every repo with its worktrees, agents, open lanes and release turn.",
		},
		{
			ID: "ui.work.prev_tab", Surface: WindowOnly, Noun: "ui", Verb: "work_prev_tab", Tier: "atomic", Mode: "normal", DefaultKey: "(", When: "workTab==true",
			Title: "Previous Work tab", ShortLabel: "prev tab",
			Description: "Go to the previous tab of the Work page.",
		},
		{
			ID: "ui.work.next_tab", Surface: WindowOnly, Noun: "ui", Verb: "work_next_tab", Tier: "atomic", Mode: "normal", DefaultKey: ")", When: "workTab==true",
			Title: "Next Work tab", ShortLabel: "next tab",
			Description: "Go to the next tab of the Work page.",
		},
	}
}
