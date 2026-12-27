package catalog

// turnReplyActions are about the replies of a turn. Of several replies the last is the
// answer; the earlier ones open in place.
func turnReplyActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "turn.toggle_replies", Surface: WindowOnly, Noun: "turn", Verb: "toggle_replies", Single: true,
			Title: "Show or hide earlier replies", ShortLabel: "earlier replies",
			Description: "A turn whose agent answered more than once shows its last reply as the answer. This opens the earlier replies in place, and closes them again.",
			Tier:        "atomic", Mode: "minor.turn", DefaultKey: "Z",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn"}},
		},
		{
			ID: "summary.toggle_replies", Surface: WindowOnly, Noun: "summary_report", Verb: "toggle_replies", Single: true,
			Title: "Show or hide earlier replies", ShortLabel: "earlier replies",
			Description: "Opens the earlier replies of the turn that this report is about, and closes them again.",
			Tier:        "atomic", Mode: "minor.summary_report", DefaultKey: "Z",
			When:   "focusedKind==summary_report",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "summary_report"}},
		},
		{
			ID: "turn.answer", Noun: "turn", Verb: "answer", Single: true,
			Title: "Answer of a turn", ShortLabel: "answer",
			Description: "The answer of a turn: its last reply, with the earlier replies beside it. The record keeps the whole response.",
			Tier:        "atomic", Mode: "minor.turn",
			When:   "focusedKind==turn",
			Params: []ParamSpec{{Name: "id", Type: "ref", TargetKind: "turn", Required: true}},
		},
	}
}
