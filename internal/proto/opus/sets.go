// Package opus holds the opus template sets.
package opus

import "bright/internal/proto"

// Sets returns one set per design skill.
func Sets() []proto.Set {
	return []proto.Set{
		newSet("create-agent-tui", "One long scroll",
			"The skill is a REPL kit, so there are no panes: everything prints into one column, and tool display, prompt style and loader are choices you can switch live.",
			newAgentSession, newToolLog, newSessionCard, newAgentSetup, newApprovals, newRunStatus),
		newSet("tui-design-gfargo", "Proven shapes",
			"The skill teaches from apps that work, so each template borrows one: lazygit, k9s, a diff viewer, huh, fzf and less +F, each with one border at most and a plan for narrow screens.",
			newWorkbench, newDrill, newDiffReview, newStepForm, newFinder, newFollow),
	}
}
