package keymap

import okeymap "ofam.dev/o-tui/keymap"

type (
	GapReport         = okeymap.GapReport
	PrefixBudget      = okeymap.PrefixBudget
	MinorEncroachment = okeymap.MinorEncroachment
	PrefixOcclusion   = okeymap.PrefixOcclusion
)

var brightGapOptions = okeymap.GapOptions{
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
}

// AnalyzeGaps inspects Bright bindings and delegates keyspace analysis to ofam.dev/o-tui/keymap.
func AnalyzeGaps(bindings []Binding) GapReport {
	out := make([]okeymap.Binding, len(bindings))
	for i, b := range bindings {
		out[i] = okeymap.Binding{
			ID:     b.ID,
			Key:    b.Key,
			Mode:   b.Mode,
			When:   b.When,
			Action: b.Action,
			Label:  b.Label,
			Args:   b.Args,
		}
	}
	return okeymap.AnalyzeGaps(out, brightGapOptions)
}
