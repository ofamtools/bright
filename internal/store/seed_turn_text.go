package store

import "bright/internal/domain"

func turnTextSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.AllRepliesSetting: {
			"title": "Show All Replies of a Turn", "value": false, "valueType": "bool", "category": "display",
			"description": "Off: when an agent answered a turn more than once, the last reply is the answer, and a line says how many came before (Z opens them). On: all replies are shown one after the other, as before.",
		},
		domain.TurnTextSetting: {
			"title": "Text of Agent Turns", "value": domain.TurnTextAgent, "valueType": "enum", "category": "signals",
			"options":     []string{domain.TurnTextAgent, domain.TurnTextScreen},
			"description": "agent: whole prompts and answers. What a hook reports is stored; the rest is read from the file of the agent when you look at it. The screen counts only when there is nothing else. screen: only what can be read off the screen, which cuts long answers.",
		},
		domain.TurnQuietSetting: {
			"title": "End of a Waiting Turn (min)", "value": 60, "valueType": "int", "category": "signals",
			"description": "An agent can stop while helpers or a server that it started still run. Its turn waits for what they bring, and gets its summary and topics after that. When nothing new came for this many minutes, the turn counts as over. If the agent goes on later, the summary is made again. 0: wait until your next message or the end of the pane.",
		},
	}
}

// turnTextProps say how complete the texts of a turn are and where they come from.
func turnTextProps() []map[string]any {
	return []map[string]any{
		{"name": domain.TextStateProp, "type": string(domain.PropEnum), "options": []string{domain.TextOpen, domain.TextWhole, domain.TextScreen}},
		{"name": "wholeAt", "type": string(domain.PropString)},
		{"name": domain.OverByProp, "type": string(domain.PropEnum), "options": []string{domain.OverByAgent, domain.OverByNext, domain.OverByPane, domain.OverByQuiet}},
		{"name": domain.StoppedAtProp, "type": string(domain.PropString)},
		{"name": domain.AnsweredWithProp, "type": string(domain.PropRef), "targetKind": "turn"},
		{"name": "promptSource", "type": string(domain.PropString)},
		{"name": "captureSource", "type": string(domain.PropString)},
		{"name": "sessionId", "type": string(domain.PropString)},
		{"name": "transcriptPath", "type": string(domain.PropPath)},
	}
}
