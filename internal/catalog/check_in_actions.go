package catalog

// checkInActions are how it goes with a step that is not done yet.
func checkInActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "check_in.answer", Noun: "check_in", Verb: "answer", Tier: "atomic", Mode: "normal",
			Title: "Say how a step goes", ShortLabel: "say how it goes",
			Description: "For the agent of a step that is not done yet: what it does now, what holds it up, how much is left, and whether it is stuck. It does not end the step. It can be said at any time, not only when Bright asks.",
			Params: []ParamSpec{
				{Name: "doing", Type: "string", Required: true, Description: "What you do now"},
				{Name: "holdup", Type: "string", Description: "What holds it up. Needed with stuck: the owner reads it"},
				{Name: "left", Type: "string", Description: "What is still to do"},
				{Name: "stuck", Type: "bool", Description: "You cannot go on, or need something from the owner. The owner hears of it"},
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Pipeline run ID (defaults to $BRIGHT_RUN_ID)"},
				{Name: "stepId", Type: "string", Description: "Pipeline step ID (defaults to $BRIGHT_STEP_ID)"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Agent pane ID (defaults to $BRIGHT_PANE_ID)"},
				{Name: "token", Type: "string", Description: "Per-step verification token (defaults to $BRIGHT_STEP_TOKEN)"},
			},
		},
		{
			ID: "check_in.list", Noun: "check_in", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List the check-ins of a run", ShortLabel: "list check-ins",
			Description: "When Bright asked the agents of a run how it goes, what they said, and when it asks next. The newest is last.",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Without it: of all runs"},
				{Name: "stuck", Type: "bool", Description: "Only those whose agent is stuck, while the owner has not decided"},
			},
		},
		{
			ID: "check_in.go_on", Noun: "check_in", Verb: "go_on", Tier: "atomic", Mode: "normal",
			Title: "Let a step go on", ShortLabel: "let it go on",
			Description: "The agent of a step goes on, and Bright asks it nothing for as long as the step says, 40 minutes if it says nothing. It closes the decision about that agent.",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run", Required: true},
				{Name: "stepId", Type: "string", Required: true, Description: "Pipeline step ID"},
			},
		},
		{
			ID: "check_in.fresh_agent", Noun: "check_in", Verb: "fresh_agent", Tier: "atomic", Mode: "normal",
			Title: "Give a step to a fresh agent", ShortLabel: "fresh agent",
			Description: "Stops the agent that has a step and starts the step again with a new one. The new one gets the prompt of the step, what the old one said last when Bright asked, and your note. A pane that was open before the run stays open, and its agent is told to leave the step alone.",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run", Required: true},
				{Name: "stepId", Type: "string", Required: true, Description: "Pipeline step ID"},
				{Name: "note", Type: "string", Description: "What the new agent has to know besides"},
			},
		},
	}
}
