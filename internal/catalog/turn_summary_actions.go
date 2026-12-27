package catalog

// turnSummaryActions are about the summary that a model made of a turn.
func turnSummaryActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "turn.summarize_again", Noun: "turn", Verb: "summarize_again",
			Title: "Make this summary again", ShortLabel: "summary again",
			Description: "Let the model make a new summary of a finished turn from its whole answer, in the background and within the calls per hour. The old one stays until then, and is in the history of the turn after it. A summary that was edited by hand is never replaced.",
			Tier:        "mid", Mode: "minor.turn",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn", Required: true}},
		},
	}
}
