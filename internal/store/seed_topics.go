package store

import "bright/internal/domain"

// topicNoun is a specific thing that you talk about with agents, in any pane.
func topicNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "topic",
		LabelProp:   "title",
		Plural:      "Topics",
		Icon:        "◈",
		Color:       "teal",
		Description: "Specific things that you talk about with agents. A turn, or a part of its text, is linked to each topic it is about.",
		ParentProp:  "parentId",
		Columns:     []string{"title", "description", "otherNames", "parentId", "projectId"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "description", Type: domain.PropText},
			{Name: "otherNames", Label: "Other Names", Type: domain.PropString, Description: "Names that mean the same, separated by commas"},
			{Name: "parentId", Label: "Part Of", Type: domain.PropRef, TargetKind: "topic"},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			{Name: "color", Type: domain.PropColor},
			{Name: "icon", Type: domain.PropString},
			{Name: "madeBy", Label: "Made By", Type: domain.PropEnum, Options: []string{domain.TopicByOwner, domain.TopicByModel}, Default: domain.TopicByOwner},
			{Name: "mergedFrom", Label: "Merged From", Type: domain.PropString, Description: "Topics that became this one"},
		},
	}
}

func topicSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.TopicsSetting: {
			"title": "Sort Conversations by Topic", "value": true, "valueType": "bool", "category": "agents",
			"description": "After an exchange with an agent, a small model links each part of your text to its topic, with your Claude login. It gets the text of the exchange without anything that looks like a secret. Your own changes always win. Off: only you link topics. Exchanges from while it is off are not sorted later by themselves.",
		},
		domain.TopicsPageSetting: {
			"title": "Topics Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the Topics page (what was said about each thing, in every pane) in the page picker and the page pins. Off: only the palette opens it.",
		},
		domain.ByPaneTopicsSetting: {
			"title": "Topics in By Pane", "value": true, "valueType": "bool", "category": "display",
			"description": "Show on the By pane page what each exchange is about, and a row of topics to read only one of them. Off: By pane shows the conversation without topics.",
		},
		domain.TopicsModelSetting: {
			"title": "Model That Sorts by Topic", "value": "haiku", "valueType": "string", "category": "agents",
			"description": topicsModelHelp,
		},
		domain.TopicsHarnessSetting: {
			"title": "Program That Sorts by Topic", "value": domain.AnyProgram, "valueType": "string", "category": "agents",
			"description": topicsHarnessHelp,
		},
		domain.TopicsPerHourSetting: {
			"title": "Topic Calls per Hour", "value": 60, "valueType": "int", "category": "agents",
			"description": "At most this many model calls for topics in an hour. More exchanges than that wait, and then go together in one call. 0 stops the calls.",
		},
	}
}

// keepOldTopicName makes the old title of a renamed topic one of its other names, however it
// was renamed. Otherwise the next exchange about it would make the old topic again.
func keepOldTopicName(before, after domain.Record) {
	old, now := before.StringProp("title"), after.StringProp("title")
	if after.Kind == "topic" && before.Kind == "topic" && old != "" && old != now {
		after.Props["otherNames"] = domain.AddTopicNames(now, after.StringProp("otherNames"), old)
	}
}
