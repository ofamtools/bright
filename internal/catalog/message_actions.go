package catalog

// messageActions are the actions of the messages that wait for a pane.
func messageActions() []ActionSpec {
	id := ParamSpec{Name: "id", Type: "ref", TargetKind: "message", Required: true, Description: "Message"}
	const focused = "focusedKind==message"
	return []ActionSpec{
		{
			ID: "message.send", Noun: "message", Verb: "send", Tier: "mid", Mode: "normal",
			Title: "Send message to pane", ShortLabel: "send message",
			Description: "Send a text to a pane. From an agent it waits for the user's okay; check its state with message.list and do not send it again.",
			Params: []ParamSpec{
				{Name: "paneId", Type: "ref", TargetKind: "pane", Required: true, Description: "The pane that gets it"},
				{Name: "text", Type: "string", Required: true},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "The task it is about"},
				{Name: "laneId", Type: "ref", TargetKind: "lane", Description: "The lane it is about"},
				{Name: "answerTo", Type: "ref", TargetKind: "message", Description: "The message it answers"},
				{Name: "submit", Type: "bool", Default: true, Description: "Press enter after the text"},
			},
		},
		{
			ID: "message.list", Noun: "message", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List messages", ShortLabel: "messages",
			Description: "List the messages to panes with their state: waiting, approved, sent or dropped. The note says what a message waits for.",
			Params: []ParamSpec{
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Only messages to this pane"},
				{Name: "state", Type: "string", Enum: []string{"waiting", "approved", "sent", "dropped"}},
				{Name: "limit", Type: "int", Default: 50},
			},
		},
		{
			ID: "message.approve", Noun: "message", Verb: "approve", Tier: "atomic", Mode: "minor.message", DefaultKey: "S",
			Title: "Give the okay for a message", ShortLabel: "send", When: focused,
			Description: "Send a waiting message. It goes when the input box is empty and the agent has finished its turn. Only the user can do this, in Bright itself.",
			Params: []ParamSpec{
				id,
				{Name: "text", Type: "string", Description: "The text you read; it is refused if the message changed since"},
				{Name: "now", Type: "bool", Default: false, Description: "The input box is empty: send it now, whatever Bright thinks"},
			},
		},
		{
			ID: "message.wait", Noun: "message", Verb: "wait", Tier: "atomic", Mode: "minor.message", DefaultKey: "w",
			Title: "Let a message wait", ShortLabel: "wait", When: focused,
			Description: "Take back the okay for a message, or bring back a dropped one.",
			Params:      []ParamSpec{id},
		},
		{
			ID: "message.drop", Noun: "message", Verb: "drop", Tier: "atomic", Mode: "minor.message", DefaultKey: "x",
			Title: "Drop message", ShortLabel: "drop", When: focused,
			Description: "Do not send a message. Its record stays, and message.wait brings it back.",
			Params:      []ParamSpec{id},
		},
		{
			ID: "message.edit", Noun: "message", Verb: "edit", Tier: "atomic", Mode: "minor.message",
			Title: "Edit message", ShortLabel: "edit text",
			Description: "Change the text of a message that is not sent yet.",
			Params:      []ParamSpec{id, {Name: "text", Type: "string", Required: true}},
		},
		{
			ID: "message.move", Noun: "message", Verb: "move", Tier: "atomic", Mode: "minor.message",
			Title: "Send message to another pane", ShortLabel: "other pane", When: focused,
			Description: "Change which pane gets a message, and give the okay for it. Only the user can do this, in Bright itself.",
			Params:      []ParamSpec{id, {Name: "paneId", Type: "ref", TargetKind: "pane", Required: true, Description: "The pane that gets it"}},
		},
		{
			ID: "message.let_through", Noun: "message", Verb: "let_through", Tier: "high", Mode: "normal", DefaultKey: "g z",
			Title: "Let messages through until I am back", ShortLabel: "let messages through",
			Description: "Turn sending without your okay on or off. It turns itself off when you come back. Only the user can do this, in Bright itself.",
			Params:      []ParamSpec{{Name: "on", Type: "string", Enum: []string{"true", "false"}, Description: "Without it, switch to the other"}},
		},
		{
			ID: "ui.message.review", Surface: WindowOnly, Noun: "message", Verb: "review", Tier: "high", Mode: "normal", DefaultKey: "g n",
			Title: "Review waiting messages", ShortLabel: "waiting messages",
			Description: "Open the messages that wait for the pane you are on, or else for the next pane that has some.",
			Params:      []ParamSpec{{Name: "paneId", Type: "ref", TargetKind: "pane"}},
		},
	}
}
