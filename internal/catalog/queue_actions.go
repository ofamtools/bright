package catalog

// entryParams name an entry, or the ones with these branches that a run took.
func entryParams() []ParamSpec {
	return []ParamSpec{
		{Name: "id", Type: "ref", TargetKind: "queue_entry"},
		{Name: "branches", Type: "json", Description: "Instead of id: a list of branches, or of their commits, that the run took. An empty list does nothing"},
		{Name: "runId", Type: "ref", TargetKind: "run", Description: "The run that took them. Default: $BRIGHT_RUN_ID"},
	}
}

// queueActions gather entries and start a pipeline with them.
func queueActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "queue.add", Noun: "queue", Verb: "add", Tier: "atomic", Mode: "normal",
			Title: "Hand in to a queue", ShortLabel: "hand in",
			Description: "Hand in one thing, such as a branch. The queue makes it ready and takes it when it is its turn. A branch that waits there already gets the new text, and with a newer commit it is made ready again. A pane, lane or task that is not there any more is left out, and the message says so.",
			Params: []ParamSpec{
				{Name: "queueId", Type: "ref", TargetKind: "queue", Description: "Default: the queue of the repo that the folder is in"},
				{Name: "title", Type: "string"},
				{Name: "branch", Type: "string", Description: "Default: the branch you are on"},
				{Name: "commit", Type: "string", Description: "Default: the last commit of the branch"},
				{Name: "text", Type: "string", Description: "What is new in it, in your words"},
				{Name: "handoff", Type: "string", Stdin: true, Description: "What was done, what is open or not tested, and what to look at: a text, or the name of a file with it"},
				{Name: "values", Type: "json", Description: "Values that the pipelines can read"},
				{Name: "path", Type: "dir", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "laneId", Type: "ref", TargetKind: "lane", MayBeGone: true},
				{Name: "paneId", Type: "ref", TargetKind: "pane", MayBeGone: true, Description: "Default: $BRIGHT_PANE_ID"},
				{Name: "taskId", Type: "ref", TargetKind: "task", MayBeGone: true},
			},
		},
		{
			ID: "queue.take", Noun: "queue", Verb: "take", Tier: "atomic", Mode: "normal",
			Title: "Take what is ready", ShortLabel: "take",
			Description: "Take the entries that are ready, the oldest first, for a run. One whose branch has a newer commit is made ready again instead, and one that git cannot look at just now stays for the next run. The run says with queue.done what is in, and with queue.put_back what it did not use.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue", Required: true},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Default: $BRIGHT_RUN_ID"},
			},
		},
		{
			ID: "queue.give_back", Noun: "queue", Verb: "give_back", Tier: "atomic", Mode: "normal", Sends: true,
			Title: "Give an entry back", ShortLabel: "give back",
			Description: "Give an entry back to the one who handed it in, with the reason. Also while a run has it: branch.push of that run then refuses, so that it begins again without it. Refused from the moment the push begins.",
			Params: append(entryParams(),
				ParamSpec{Name: "reason", Type: "string", Required: true, Description: "Its first line is the short reason"},
				ParamSpec{Name: "tries", Type: "json", Description: `How it was found out: [{"what": text, "ok": true or false, "result": text, "seconds": number}]`},
			),
		},
		{
			ID: "queue.done", Noun: "queue", Verb: "done", Tier: "atomic", Mode: "normal",
			Title: "Say that an entry is in", ShortLabel: "is in",
			Description: "Say that the work with an entry is over and it is in. A run says it of each entry that it used. What it says nothing about stays in the queue. One that was given back too late, and is in all the same, says so.",
			Params:      entryParams(),
		},
		{
			ID: "queue.put_back", Noun: "queue", Verb: "put_back", Tier: "atomic", Mode: "normal",
			Title: "Put an entry back for the next run", ShortLabel: "put back",
			Description: "Say that this run does not use an entry that it took. It is made ready again and goes into the next one. After 3 times it waits for you. One that was given back meanwhile stays so.",
			Params:      append(entryParams(), ParamSpec{Name: "reason", Type: "string"}),
		},
		{
			ID: "queue.use_commit", Noun: "queue", Verb: "use_commit", Tier: "atomic", Mode: "normal",
			Title: "Say for which commit an entry is ready", ShortLabel: "use commit",
			Description: "Say for which commit an entry becomes ready, such as the one that was accepted. The pipeline that makes it ready says it. Without it that is the one which was handed in. When the branch has another one by the end, it is made ready again.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "queue_entry", Required: true},
				{Name: "commit", Type: "string", Required: true, Description: "On the branch of the entry, and the one that was handed in or a later one"},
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
	}
}
