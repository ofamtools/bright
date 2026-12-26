package catalog

// queueActions gather entries and start a pipeline with them.
func queueActions() []ActionSpec {
	return notBuilt([]ActionSpec{
		{
			ID: "queue.add", Noun: "queue", Verb: "add", Tier: "atomic", Mode: "normal",
			Title: "Hand in to a queue", ShortLabel: "hand in",
			Description: "Hand in one thing, such as a branch with its exact commit. The queue makes it ready and takes it when it is its turn.",
			Params: []ParamSpec{
				{Name: "queueId", Type: "ref", TargetKind: "queue", Description: "Default: the queue of the repo"},
				{Name: "title", Type: "string"},
				{Name: "branch", Type: "string", Description: "Default: the branch you are on"},
				{Name: "commit", Type: "string", Description: "Default: the last commit of the branch"},
				{Name: "text", Type: "string", Description: "What is new in it, in your words"},
				{Name: "values", Type: "json", Description: "Values that the pipelines can read"},
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "laneId", Type: "ref", TargetKind: "lane"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Default: $BRIGHT_PANE_ID"},
				{Name: "taskId", Type: "ref", TargetKind: "task"},
			},
		},
		{
			ID: "queue.take", Noun: "queue", Verb: "take", Tier: "atomic", Mode: "normal", Answers: true,
			Title: "Take what is ready", ShortLabel: "take",
			Description: "Take the entries that are ready, the oldest first, for a run.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue", Required: true},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Default: $BRIGHT_RUN_ID"},
			},
		},
		{
			ID: "queue.give_back", Noun: "queue", Verb: "give_back", Tier: "atomic", Mode: "normal", Sends: true,
			Title: "Give an entry back", ShortLabel: "give back",
			Description: "Give an entry back to the one who handed it in, with the reason.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue_entry", Required: true},
				{Name: "reason", Type: "string", Required: true},
			},
		},
		{
			ID: "queue.close", Noun: "queue", Verb: "close", Tier: "atomic", Mode: "normal",
			Title: "Close an entry", ShortLabel: "close",
			Description: "Take an entry out of the queue. Its branch stays.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue_entry", Required: true},
			},
		},
		{
			ID: "queue.hold", Noun: "queue", Verb: "hold", Tier: "atomic", Mode: "normal",
			Title: "Hold a queue", ShortLabel: "hold",
			Description: "Start nothing more from this queue, or go on.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue", Required: true},
				{Name: "on", Type: "bool", Default: true},
			},
		},
		{
			ID: "queue.start", Noun: "queue", Verb: "start", Tier: "atomic", Mode: "normal", Sends: true,
			Title: "Start a queue now", ShortLabel: "start now",
			Description: "Start with what is ready, without waiting for the pause.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue", Required: true},
			},
		},
	})
}
