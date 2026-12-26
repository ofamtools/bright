package catalog

// coordinationTurnActions let one at a time have something.
func coordinationTurnActions() []ActionSpec {
	return notBuilt([]ActionSpec{
		{
			ID: "coordination.take_turn", Noun: "coordination", Verb: "take_turn", Tier: "atomic", Mode: "normal",
			Title: "Take a turn", ShortLabel: "take a turn",
			Description: "Take a turn that only one can have at a time. Without it says who has it, in the words of that one.",
			Params: []ParamSpec{
				{Name: "name", Type: "string", Required: true, Description: "Whose turn: any name, such as test phone"},
				{Name: "words", Type: "string", Description: "What the others are told"},
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
				{Name: "paneId", Type: "ref", TargetKind: "pane"},
				{Name: "runId", Type: "ref", TargetKind: "run"},
			},
		},
		{
			ID: "coordination.end_turn", Noun: "coordination", Verb: "end_turn", Tier: "atomic", Mode: "normal",
			Title: "End your turn", ShortLabel: "end turn",
			Description: "Give the turn to whoever wants it next.",
			Params: []ParamSpec{
				{Name: "name", Type: "string", Required: true},
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
			},
		},
		{
			ID: "coordination.free_turn", Noun: "coordination", Verb: "free_turn", Tier: "atomic", Mode: "normal",
			Title: "Free a turn", ShortLabel: "free turn",
			Description: "Take the turn from one who is gone.",
			Params: []ParamSpec{
				{Name: "name", Type: "string", Required: true},
				{Name: "path", Type: "string", Description: "A folder in the repo (default: the folder you are in)"},
			},
		},
	})
}
