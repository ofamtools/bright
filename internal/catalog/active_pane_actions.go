package catalog

// activePaneActions choose between all panes and the active ones.
func activePaneActions() []ActionSpec {
	return []ActionSpec{{
		ID: "pane.toggle_active_scope", Noun: "pane", Verb: "toggle_active_scope", Tier: "atomic", Mode: "normal",
		Title: "Show only active panes", DefaultKey: "F a", ShortLabel: "active panes",
		Description: "Switch Agents, By pane and the Active Panes dock of Tasks between all panes and the active ones: those whose agent works or waits for you, or that got a prompt or worked in the last minutes. Looking at a pane or attaching to it does not make it active.",
		Params: []ParamSpec{
			{Name: "on", Type: "bool", Description: "true shows only active panes, false shows all. Without it the choice is switched"},
			{Name: "window", Type: "string", Enum: []string{"5m", "10m", "30m", "1h", "today"}, Description: "How long a pane stays active after its last prompt or work. Without it the setting stays as it is"},
		},
	}}
}
