package catalog

// connectorActions are for what comes in from other services through the Runlayer proxy.
func connectorActions() []ActionSpec {
	through := ParamSpec{Name: "integrationId", Type: "ref", TargetKind: "integration", Description: "Default: the first Runlayer integration that is on"}
	return []ActionSpec{
		{
			ID: "runlayer.find", Noun: "runlayer", Verb: "find", Tier: "atomic", Mode: "normal", Slow: true,
			Title: "Find Runlayer tools", ShortLabel: "find tools",
			Description: "Search what Runlayer offers: the tools of Slack, Linear and others with what each one takes, or its skills or agents. It runs none of them.",
			Params: []ParamSpec{
				{Name: "query", Type: "string", Description: "Such as: slack search messages"},
				{Name: "what", Type: "string", Default: "tools", Enum: []string{"tools", "skills", "agents"}},
				through,
			},
		},
		{
			ID: "runlayer.run", Noun: "runlayer", Verb: "run", Tier: "atomic", Mode: "normal", Slow: true, Sends: true, Single: true,
			Title: "Run a Runlayer tool", ShortLabel: "run tool",
			Description: "Run one tool of Runlayer and show its answer. Such a tool can send or change something that others see. Only the owner can, in a window of Bright, unless runlayer.others_run_tools is on.",
			Params: []ParamSpec{
				{Name: "tool", Type: "string", Required: true, Description: "Exact name, as runlayer.find gives it"},
				{Name: "args", Type: "json", Description: "What the tool gets"},
				{Name: "query", Type: "string", Description: "The search that finds the tool. Default: the words of its name"},
				through,
			},
		},
		{
			ID: "connector.sync", Noun: "connector", Verb: "sync", Tier: "mid", Mode: "normal", Slow: true,
			Title: "Sync connectors", ShortLabel: "sync",
			Description: "Read what is new through a connector and keep it as records, such as Slack messages. What you did with a record stays. The schedule Sync Connectors does it by itself for each connector that is on.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "connector", Description: "Default: each one that is on"},
			},
		},
		{
			ID: "slack.send_reply", Noun: "slack", Verb: "send_reply", Tier: "high", Mode: "normal", Slow: true, Sends: true, Single: true,
			Title: "Send a reply to Slack", ShortLabel: "send reply",
			Description: "Send a reply into the thread of a Slack message, through the connector that it came through, and mark the message replied. The connector must name its reply tool. Only the owner can, in a window of Bright, unless runlayer.others_run_tools is on. slack.reply only notes a reply and sends nothing.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "slack_message", Required: true},
				{Name: "text", Type: "string", Required: true, Description: "What others will read, under your name"},
			},
		},
	}
}
