package store

import "bright/internal/domain"

func activePaneSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.ThreadCardSummarySetting: {
			"title": "Tasks > Threads: What Happened in the Thread First", "value": true, "valueType": "bool", "category": "ui",
			"description": "The card of a thread with several turns begins with its last 4 turns, each in one line: what you asked and how the agent's answer begins. The view turn.card says how. Off: the card shows only the newest prompt and answer.",
		},
		domain.CleanPaneTailSetting: {
			"title": "Last Lines of a Pane Without the Agent's Own Bars", "value": true, "valueType": "bool", "category": "ui",
			"description": "Where a card has no answer of the agent yet and shows the last lines of its terminal, the rules, status bars, key hints and the input box are left out. Off: the lines as they are on the screen.",
		},
		domain.ActivePanesOnlySetting: {
			"title": "Only Active Panes", "value": false, "valueType": "bool", "category": "agents",
			"description": "Show only active panes on Agents, By pane and in the Active Panes dock of Tasks (F a switches it). A pane is active while its agent works or waits for you, and for a while after your last prompt or its last work. Looking at a pane or attaching to it does not count. Off: show all panes.",
		},
		domain.ActivePanesWindowSetting: {
			"title": "How Long a Pane Stays Active", "value": domain.DefaultActivePanesWindow, "valueType": "enum",
			"options": domain.ActivePanesWindows(), "category": "agents",
			"description": "How long a pane still counts as active after its last prompt or its last work. today: until midnight.",
		},
	}
}
