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
			ID: "check_in.list", Answers: true, Noun: "check_in", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List the check-ins of a run", ShortLabel: "list check-ins",
			Description: "When Bright asked the agents of a run how it goes, what they said, and when it asks next. The newest is last.",
			Params: []ParamSpec{
				{Name: "runId", Type: "ref", TargetKind: "run", Description: "Without it: of all runs"},
			},
		},
	}
}
