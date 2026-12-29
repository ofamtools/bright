// Package neon holds the Gemini 4 Neon template sets across all five TUI design skills.
package neon

import "ofam.dev/mabuchii/internal/proto"

const (
	modelID    = "neon"
	modelLabel = "Gemini 4 Neon"
)

// Sets returns one interactive template set per design skill.
func Sets() []proto.Set {
	return []proto.Set{
		{
			ModelID:    modelID,
			ModelLabel: modelLabel,
			SkillID:    "create-agent-tui",
			SkillLabel: "Agent TUI",
			Title:      "REPL Agent Harness",
			Thesis:     "A conversational coding-agent shell built around switchable prompt styles, collapsible tool-call trees, slash commands, and inline shell approvals.",
			New: []func() proto.Component{
				newAgentPage,
				newAgentList,
				newAgentRecord,
				newAgentForm,
				newAgentOverlay,
				newAgentFeedback,
			},
		},
		{
			ModelID:    modelID,
			ModelLabel: modelLabel,
			SkillID:    "tui-design-gfargo",
			SkillLabel: "gfargo",
			Title:      "Calm Multi-Panel Systems TUI",
			Thesis:     "Disciplined lazygit/k9s ergonomics with numeric panel jumps, clutter-audited signal budgets, responsive single-pane collapse, blur-validated forms, and ASCII fallback.",
			New: []func() proto.Component{
				newGfargoPage,
				newGfargoList,
				newGfargoRecord,
				newGfargoForm,
				newGfargoOverlay,
				newGfargoFeedback,
			},
		},
		{
			ModelID:    modelID,
			ModelLabel: modelLabel,
			SkillID:    "tui-design-hyperskills",
			SkillLabel: "Hyperskills",
			Title:      "Telemetry, Miller & Jump-Mode Studio",
			Thesis:     "High-contrast telemetry and hierarchy studio pairing mixed-weight headers, Yazi Miller columns, Posting direct-jump labels, braille/block sparklines, and explicit freshness/operation state.",
			New: []func() proto.Component{
				newHyperPage,
				newHyperList,
				newHyperRecord,
				newHyperForm,
				newHyperOverlay,
				newHyperFeedback,
			},
		},
		{
			ModelID:    modelID,
			ModelLabel: modelLabel,
			SkillID:    "tui-design-pageton",
			SkillLabel: "Pageton",
			Title:      "Editorial Product Workspace",
			Thesis:     "Restrained monochrome-first product craft with generous padding, sidebar navigation, paginated master-detail browsing, boxed form inputs with radios/dropdowns, and quiet status bars.",
			New: []func() proto.Component{
				newPagetonPage,
				newPagetonList,
				newPagetonRecord,
				newPagetonForm,
				newPagetonOverlay,
				newPagetonFeedback,
			},
		},
		{
			ModelID:    modelID,
			ModelLabel: modelLabel,
			SkillID:    "tui-experiences-ofam",
			SkillLabel: "OFAM",
			Title:      "OFAM Interconnected Canvas",
			Thesis:     "Spacious web-grade horizontal bands weaving pipelines, tasks, lanes, panes, and PRs with flat card focus, 2-char lane dots, 1-key '.' scoped fuzzy action menus, zero raw IDs, and Law-1 all-properties parity.",
			New: []func() proto.Component{
				newOfamPage,
				newOfamList,
				newOfamRecord,
				newOfamForm,
				newOfamOverlay,
				newOfamFeedback,
			},
		},
	}
}
