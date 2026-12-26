package catalog

// topicActions sort what was said to agents by topic. What a person or an agent changes here
// is never changed back by the model that sorts.
func topicActions() []ActionSpec {
	id := ParamSpec{Name: "id", Type: "ref", TargetKind: "topic", Required: true, Description: "Topic"}
	turn := ParamSpec{Name: "turnId", Type: "ref", TargetKind: "turn", Required: true, Description: "The exchange"}
	words := ParamSpec{Name: "words", Type: "string", Description: "Only the part of the text with these words; without them, all of it"}
	return []ActionSpec{
		{
			ID: "ui.page.topics", Noun: "ui", Verb: "page_topics", Tier: "atomic", Mode: "normal",
			Title: "Open Topics", ShortLabel: "topics",
			Description: "Open the Topics page: every topic, all that was said about it in any pane one exchange at a time, and what is linked to it.",
		},
		{
			ID: "topic.list", Answers: true, Noun: "topic", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List topics", ShortLabel: "topics",
			Description: "List the topics, with how many exchanges are about each and when the last one was.",
			Params: []ParamSpec{
				{Name: "search", Type: "string", Description: "Only topics with this in a name or the description"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Only what was said in this pane"},
			},
		},
		{
			ID: "topic.turns", Answers: true, Noun: "topic", Verb: "turns", Tier: "atomic", Mode: "normal",
			Title: "List what was said about a topic", ShortLabel: "said about it",
			Description: "List the exchanges about a topic in every pane, with the words that are about it, the oldest first.",
			Params: []ParamSpec{
				id,
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Only what was said in this pane"},
				{Name: "below", Type: "bool", Default: true, Description: "Also the topics that are part of it"},
				{Name: "limit", Type: "int", Default: 100, Description: "At most this many, the newest"},
			},
		},
		{
			ID: "topic.create", Noun: "topic", Verb: "create", Tier: "atomic", Mode: "normal",
			Title: "New topic", ShortLabel: "new topic",
			Description: "Make a topic. If one with the same name exists, you get that one.",
			Params: []ParamSpec{
				{Name: "title", Type: "string", Required: true, Description: "Name of a specific thing, such as By pane page"},
				{Name: "description", Type: "string", Description: "One sentence on what it is; the model chooses by it"},
				{Name: "otherNames", Type: "string", Description: "Names that mean the same, separated by commas"},
				{Name: "under", Type: "ref", TargetKind: "topic", Description: "The topic it is part of"},
				{Name: "projectId", Type: "ref", TargetKind: "project"},
			},
		},
		{
			ID: "topic.rename", Noun: "topic", Verb: "rename", Tier: "atomic", Mode: "normal",
			Title: "Rename topic", ShortLabel: "rename topic",
			Description: "Give a topic another name. The old one stays as one of its other names.",
			Params:      []ParamSpec{id, {Name: "title", Type: "string", Required: true, Description: "The new name"}},
		},
		{
			ID: "topic.merge", Noun: "topic", Verb: "merge", Tier: "mid", Mode: "normal",
			Title: "Merge topic into another", ShortLabel: "merge topic",
			Description: "Move everything that is linked to a topic to another one and remove it. Its names become other names of the other topic.",
			Params:      []ParamSpec{id, {Name: "into", Type: "ref", TargetKind: "topic", Required: true, Description: "The topic that stays"}},
		},
		{
			ID: "topic.move", Noun: "topic", Verb: "move", Tier: "atomic", Mode: "normal",
			Title: "Move topic below another", ShortLabel: "move topic",
			Description: "Make a topic a part of another one, or a topic of its own.",
			Params:      []ParamSpec{id, {Name: "under", Type: "ref", TargetKind: "topic", Description: "The topic it is part of; without one, it stands alone"}},
		},
		{
			ID: "topic.link", Noun: "topic", Verb: "link", Tier: "atomic", Mode: "normal",
			Title: "Link an exchange to a topic", ShortLabel: "link topic",
			Description: "Say that an exchange, or a part of its text, is about a topic. A topic that does not exist is made.",
			Params:      []ParamSpec{turn, {Name: "topic", Type: "string", Required: true, Description: "Name of the topic"}, words},
		},
		{
			ID: "topic.unlink", Noun: "topic", Verb: "unlink", Tier: "atomic", Mode: "normal",
			Title: "Take a topic off an exchange", ShortLabel: "take topic off",
			Description: "Say that an exchange, or a part of its text, is not about a topic. The model does not link it again.",
			Params:      []ParamSpec{turn, id, words},
		},
		{
			ID: "topic.change", Noun: "topic", Verb: "change", Tier: "mid", Mode: "normal",
			Title: "Change the topic of an exchange", ShortLabel: "change topic",
			Description: "Move the link of an exchange, or of a part of its text, from a wrong topic to the right one. A topic that does not exist is made.",
			Params:      []ParamSpec{turn, id, {Name: "topic", Type: "string", Required: true, Description: "Name of the right topic"}, words},
		},
		{
			ID: "topic.sort", Noun: "topic", Verb: "sort", Tier: "mid", Mode: "normal",
			Title: "Sort an exchange by topic again", ShortLabel: "sort again",
			Description: "Let the model find the topics of one exchange again, in the background. Links made by hand stay.",
			Params:      []ParamSpec{turn},
		},
		{
			ID: "topic.sort_older", Noun: "topic", Verb: "sort_older", Tier: "high", Mode: "normal",
			Title: "Sort older conversations by topic", ShortLabel: "sort older",
			Description: "Say how many older exchanges have no topics yet and how many model calls they take. With run, sort them in the background, several in one call and within the calls per hour.",
			Params: []ParamSpec{
				{Name: "run", Type: "bool", Default: false, Description: "Do it; without this nothing is sent and nothing changes"},
				{Name: "stop", Type: "bool", Default: false, Description: "Forget what still waits from an earlier run"},
				{Name: "days", Type: "int", Default: 0, Description: "Only the last days; 0 is all"},
				{Name: "limit", Type: "int", Default: 1000, Description: "At most this many exchanges, the newest"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Only this pane"},
			},
		},
		{
			ID: "topic.status", Answers: true, Noun: "topic", Verb: "status", Tier: "atomic", Mode: "normal",
			Title: "How the sorting by topic goes", ShortLabel: "topic sorting",
			Description: "Show how many exchanges wait for their topics, the model calls of the last hour and day with their price, and the last problem.",
		},
	}
}
