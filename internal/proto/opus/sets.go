// Package opus holds the opus template sets.
package opus

import "ofam.dev/mabuchii/internal/proto"

// Sets returns one set per design skill.
func Sets() []proto.Set {
	return []proto.Set{
		newSet("create-agent-tui", "One long scroll",
			"The skill is a REPL kit, so there are no panes: everything prints into one column, and tool display, prompt style and loader are choices you can switch live.",
			newAgentSession, newToolLog, newSessionCard, newAgentSetup, newApprovals, newRunStatus),
		newSet("tui-design-gfargo", "Proven shapes",
			"The skill teaches from apps that work, so each template borrows one: lazygit, k9s, a diff viewer, huh, fzf and less +F, each with one border at most and a plan for narrow screens.",
			newWorkbench, newDrill, newDiffReview, newStepForm, newFinder, newFollow),
		newSet("tui-design-hyperskills", "Honest instruments",
			"The skill starts from the data and its state, so these are measuring tools: charts with units and ages, gaps that are not zeros, and operations that say sent, done or unknown.",
			newDashboard, newColumns, newWaterfall, newWorkspace, newBatch, newScope),
		newSet("tui-design-pageton", "Every state designed",
			"The skill asks for a premium product, not a debug console: one accent, two cells of margin, the same status bar everywhere, and a designed screen for empty, loading, failed and finished.",
			newOverview, newGrid, newTaskRecord, newTaskForm, newPalette, newImporter),
		newSet("tui-experiences-ofam", "A living web of work",
			"Your own rules: every record carries its whole web, focus goes card to card, nothing has a border, button or raw id, and the . key does anything to whatever is lit.",
			newWebPage, newFlow, newDecision, newSentence, newAnything, newRiver),
	}
}
