// Package neon holds the Gemini 4 Neon template sets across all five TUI design skills.
package neon

import "bright/internal/proto"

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
	}
}
