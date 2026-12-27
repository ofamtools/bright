package catalog

// releaseActions write and read the records of releases. The steps of a pipeline write them by the way:
// these are for what was done outside of one.
func releaseActions() []ActionSpec {
	id := ParamSpec{Name: "id", Type: "ref", TargetKind: "release", Required: true}
	part := ParamSpec{Name: "id", Type: "ref", TargetKind: "release_part", Required: true}
	return []ActionSpec{
		{
			ID: "release.open", Noun: "release", Verb: "open", Tier: "atomic", Mode: "normal",
			Title: "Open a release", ShortLabel: "open release",
			Description: "Make a release that nobody works on yet. The next run of its queue goes on with it.",
			Params: []ParamSpec{
				{Name: "queueId", Type: "ref", TargetKind: "queue", Description: "The queue that is to make it"},
				{Name: "repoId", Type: "ref", TargetKind: "repo", Description: "Default: the repo of the queue"},
				{Name: "version", Type: "string", Description: "It can change until the release is out"},
				{Name: "summary", Type: "string", Description: "What it is about, in one line"},
			},
		},
		{
			ID: "release.add_part", Noun: "release", Verb: "add_part", Tier: "atomic", Mode: "normal",
			Title: "Add a branch to a release", ShortLabel: "add branch",
			Description: "Write down that a branch, or an entry of a queue, is in a release. It changes no branch and no queue.",
			Params: []ParamSpec{
				id,
				{Name: "entryId", Type: "ref", TargetKind: "queue_entry"},
				{Name: "branch", Type: "string"},
				{Name: "commit", Type: "string"},
				{Name: "try", Type: "int", Description: "Default: the last one"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
				{Name: "laneId", Type: "ref", TargetKind: "lane"},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "worktreeId", Type: "ref", TargetKind: "worktree"},
			},
		},
		{
			ID: "release.drop_part", Noun: "release", Verb: "drop_part", Tier: "atomic", Mode: "normal", Destructive: true,
			Title: "Take a branch out of the record of a release", ShortLabel: "drop branch",
			Description: "Remove what is written down about a branch in one try of a release. The branch itself stays.",
			Params:      []ParamSpec{part},
		},
		{
			ID: "release.set_outcome", Noun: "release", Verb: "set_outcome", Tier: "atomic", Mode: "normal",
			Title: "Say what became of a branch in a release", ShortLabel: "set outcome",
			Description: "Say what became of a branch in one try of a release, and why.",
			Params: []ParamSpec{
				part,
				{Name: "outcome", Type: "string", Required: true, Enum: []string{"taken", "went_out", "left_out", "went_back", "stopped"}},
				{Name: "reason", Type: "string"},
			},
		},
		{
			ID: "release.take_tag", Noun: "release", Verb: "take_tag", Tier: "atomic", Mode: "normal",
			Title: "Make the release of a tag", ShortLabel: "take tag",
			Description: "Write down the release of a tag that is there already, such as one that was made by hand. When it has one, nothing changes.",
			Params: []ParamSpec{
				{Name: "repoId", Type: "ref", TargetKind: "repo", Required: true},
				{Name: "tag", Type: "string", Required: true, Description: "Such as v1.2.3"},
			},
		},
		{
			ID: "release.give_up", Noun: "release", Verb: "give_up", Tier: "atomic", Mode: "normal",
			Title: "Give a release up", ShortLabel: "give up",
			Description: "Close a release that does not come out. Its number is free again. One that is out, or that a run is making, is refused.",
			Params:      []ParamSpec{id, {Name: "reason", Type: "string"}},
		},
		{
			ID: "record.find_release", Noun: "record", Verb: "find_release", Tier: "mid", Mode: "normal",
			Title: "Which release has this", ShortLabel: "which release",
			Description: "Name the releases that a task, lane, pane, worktree, run, queue entry, change, setting, key or noun was in, the newest first, with what became of it there.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "Such as task"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "record.why_not_out", Noun: "record", Verb: "why_not_out", Tier: "mid", Mode: "normal",
			Title: "Why is this not out", ShortLabel: "why not out",
			Description: "Say in which release the work for a task, lane, pane, worktree or queue entry went out, or why it is not out yet: at which step it is, what it waits for, why it went back, and the tries before.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Required: true, Description: "Such as task"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Required: true},
			},
		},
		{
			ID: "release.start", Noun: "release", Verb: "start", Tier: "high", Mode: "normal", Sends: true,
			Title: "Release what is ready", ShortLabel: "release now",
			Description: "Start the queue that makes the releases now, with what is ready in it.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "release", Description: "The release that waits. Default: the next one of the only queue that makes releases"},
				{Name: "queueId", Type: "ref", TargetKind: "queue"},
			},
		},
		{
			ID: "release.take_over_old", Noun: "release", Verb: "take_over_old", Tier: "high", Mode: "normal",
			Title: "Take over old releases", ShortLabel: "take over old",
			Description: "Write down the releases that were made before, from the tags, the runs, the queue and the program. What is not known stays empty, and what is there already stays as it is. The daemon does it once by itself.",
		},
	}
}
