package keymap

import okeymap "ofam.dev/o-tui/keymap"

type (
	GapReport         = okeymap.GapReport
	PrefixBudget      = okeymap.PrefixBudget
	MinorEncroachment = okeymap.MinorEncroachment
	PrefixOcclusion   = okeymap.PrefixOcclusion
	ToolClash         = okeymap.ToolClash
)

var mabuchiiGapOptions = okeymap.GapOptions{
	ShellGlobalKeys: []string{
		"esc", "1", "2", "3", "4", "5", "6", "7", "8", "9",
		"w", "b", "ctrl+w", "ctrl+o", "ctrl+i", "alt+o", "alt+i",
		"ctrl+shift+o", "ctrl+shift+i", "ctrl+v",
	},
	ShellGlobalPrefixes: []string{"ctrl+w", "ctrl+a"},
	ShellPrefixSubkeys: map[string][]string{
		"ctrl+w": {"h", "j", "k", "l", "w", "ctrl+w", "left", "down", "up", "right"},
		"ctrl+a": {"d", "z", "[", "esc", "ctrl+a"},
	},
	ExcludeVTCtrlAliases: true,
	MaxFunctionKey:       20,
	LivePaneMode:         "minor.pane.live",
}

// AnalyzeGaps inspects bindings using Mabuchii's shell-reserved keys, VT control aliases,
// f1..f20 budget, and live-pane mode rules.
func AnalyzeGaps(bindings []Binding) GapReport {
	return okeymap.AnalyzeGaps(toLibBindings(bindings), mabuchiiGapOptions)
}

// ToolRemaps returns keys that stored bindings of toolMode assign to a tool's actions.
func ToolRemaps(toolMode string, stored, toolBindings []Binding) map[string]string {
	return okeymap.ToolRemaps(toolMode, toLibBindings(stored), toLibBindings(toolBindings))
}

// AnalyzeToolClashes runs AnalyzeGaps with toolBindings normalized into toolMode.
func AnalyzeToolClashes(toolMode string, existing, toolBindings []Binding, remapped map[string]string) []ToolClash {
	return okeymap.AnalyzeToolClashes(toolMode, toLibBindings(existing), toLibBindings(toolBindings), remapped, mabuchiiGapOptions)
}
