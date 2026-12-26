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
	}
}

// turnTextProps say how complete the texts of a turn are and where they come from.
func turnTextProps() []map[string]any {
	return []map[string]any{
		{"name": domain.TextStateProp, "type": string(domain.PropEnum), "options": []string{domain.TextOpen, domain.TextWhole, domain.TextScreen}},
		{"name": "wholeAt", "type": string(domain.PropString)},
		{"name": domain.OverByProp, "type": string(domain.PropEnum), "options": []string{domain.OverByAgent, domain.OverByNext, domain.OverByPane}},
		{"name": domain.AnsweredWithProp, "type": string(domain.PropRef), "targetKind": "turn"},
		{"name": "promptSource", "type": string(domain.PropString)},
		{"name": "captureSource", "type": string(domain.PropString)},
		{"name": "sessionId", "type": string(domain.PropString)},
		{"name": "transcriptPath", "type": string(domain.PropPath)},
	}
}
