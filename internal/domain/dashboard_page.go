package domain

import "strings"

const (
	// DashboardPageSetting shows the Dashboard in the list of pages, the page picker and the pins.
	DashboardPageSetting = "ui.dashboard_page"
	// DashboardPageSizeSetting is how many rows each list of the Dashboard has on one page.
	DashboardPageSizeSetting = "ui.dashboard_page_size"
	// DashboardHelpersPageSizeSetting is how many helper calls the Dashboard has on one page.
	DashboardHelpersPageSizeSetting = "ui.dashboard_helpers_page_size"
	// DashboardTasksOpenRowsSetting is how many rows the tasks of the Dashboard have at most on one
	// page once some are unfolded.
	DashboardTasksOpenRowsSetting = "ui.dashboard_tasks_open_rows"
	// DashboardRowGapSetting is how many free lines are below each row of the Dashboard.
	DashboardRowGapSetting = "ui.dashboard_row_gap"
	// DashboardSmoothSetting lets the Dashboard glide to where it scrolls. Off, it jumps there.
	DashboardSmoothSetting = "ui.dashboard_smooth_scroll"
	// DashboardShowNoiseSetting adds what other people want from the owner to the Dashboard.
	DashboardShowNoiseSetting = "ui.dashboard_show_noise"
	// DashboardPaneResponseLinesSetting is how many lines of its last answer a pane shows on the
	// Dashboard, below its last prompt. With 0 a pane is a single line.
	DashboardPaneResponseLinesSetting = "ui.dashboard_pane_response_lines"
	// DashboardPaneStatusBadgeSetting shows a clear status badge pill on each row of the Panes box
	// on the Dashboard alongside the existing gutter indicators.
	DashboardPaneStatusBadgeSetting = "ui.dashboard_pane_status_badge"
	// DashboardSectionOrderSetting controls the order of section cards on the Dashboard as a
	// comma-separated list of section keys. Omitted sections are appended in default fallback order.
	DashboardSectionOrderSetting = "ui.dashboard_section_order"
	// DashboardChecklistTreeParitySetting renders an opened checklist in the Dashboard Checklists
	// box with the same tree ordering, spacers, Done divider, expanded-by-default folding, gutter
	// bars, state glyphs, and multi-state cycling as the Checklists page.
	DashboardChecklistTreeParitySetting = "ui.dashboard_checklist_tree_parity"
	// DashboardTasksModeSetting is what the Tasks box of the Dashboard lists: DashboardChecklists or
	// DashboardTasks.
	DashboardTasksModeSetting = "ui.dashboard_tasks_mode"
	// DashboardAgentTasksSourceSetting is what the Agent tasks box of the Dashboard lists:
	// DashboardAgentTaskRecords or DashboardTurns.
	DashboardAgentTasksSourceSetting = "ui.dashboard_agent_tasks_source"
	// DashboardLinksDocumentsSetting adds the saved documents to the links of the Dashboard.
	DashboardLinksDocumentsSetting = "ui.dashboard_links_include_documents"
	// DashboardChecklistBarsSetting draws a bar beside the count of a checklist, and of a task with
	// others below it.
	DashboardChecklistBarsSetting = "ui.dashboard_checklist_bars"
	// DashboardFitCardsSetting shortens card page sizes and frames the focused card on short
	// viewports so the bottom Prev/Next pager stays visible.
	DashboardFitCardsSetting = "ui.dashboard_fit_cards_to_viewport"
	// DashboardBigDigitsSetting renders scoreboard figures as 3-row half-block big digits when a
	// tile is wide enough. Off: uses the compact single-line gauge layout.
	DashboardBigDigitsSetting = "ui.dashboard_big_digits"
	// DashboardActivePipelinesStripSetting shows a full-width live strip of active releases and
	// pipelines right below the Dashboard scoreboard whenever any run or queue entry is active.
	DashboardActivePipelinesStripSetting = "ui.dashboard_active_pipelines_strip"
	// DashboardActivePipelinesMaxSetting is how many active releases and pipelines the live strip
	// shows at once, from 1 to 12.
	DashboardActivePipelinesMaxSetting = "ui.dashboard_active_pipelines_max"
	// DashboardUpdateBadgeSetting pins a motion-focusable and clickable Update button badge at the
	// top of the Dashboard's Active Releases & Pipelines strip whenever a newer build is installed.
	DashboardUpdateBadgeSetting = "ui.dashboard_update_badge"
	// DashboardInspectorPrevTurnWhileWaitingSetting keeps the previous answered prompt and response
	// visible in the Dashboard inspector while a pane's newest turn is still waiting for a response.
	DashboardInspectorPrevTurnWhileWaitingSetting = "ui.dashboard_inspector_prev_turn_while_waiting"
	// DashboardExpandedCardSetting enables the universal scrollable Expanded Card overlay for
	// non-pane, non-checklist, non-update Dashboard rows on space or expand affordance click.
	DashboardExpandedCardSetting = "ui.dashboard_expanded_card"
	// DashboardOmniComposerSetting renders the centered One-Prompt Omni-Composer directly
	// underneath Active Releases & Pipelines and above the 2-column split cards on Dashboard.
	DashboardOmniComposerSetting = "ui.dashboard_omni_composer"
	// DashboardOmniFocusOnOpenSetting automatically focuses the Dashboard Omni-Composer in
	// Insert mode whenever opening the Dashboard page.
	DashboardOmniFocusOnOpenSetting = "ui.dashboard_omni_focus_on_open"
)

const (
	// DefaultDashboardSectionOrder is the default Dashboard card order, placing Panes in the
	// second row left column and Checklists/Tasks in the third row left column.
	DefaultDashboardSectionOrder = "agents,questions,panes,flows,tasks,links,helpers,prompts"

	// DashboardChecklists lists the checklists, and one of them can be opened.
	DashboardChecklists = "checklists"
	// DashboardTasks lists all tasks as one tree.
	DashboardTasks = "tasks"

	// DashboardAgentTaskRecords lists the work that was found in the prompts.
	DashboardAgentTaskRecords = "agent_tasks"
	// DashboardTurns lists the newest exchange of each pane.
	DashboardTurns = "turns"
)

var defaultDashboardSections = []string{"agents", "questions", "panes", "flows", "tasks", "links", "helpers", "prompts"}

// ParseDashboardSectionOrder normalizes a configured Dashboard section order string into a complete
// deduplicated list of known section keys. Unknown keys are ignored, "checklists" aliases "tasks",
// and any omitted known sections are appended in DefaultDashboardSectionOrder fallback order so no
// Dashboard card can vanish accidentally.
func ParseDashboardSectionOrder(raw string) []string {
	known := make(map[string]bool, len(defaultDashboardSections))
	for _, id := range defaultDashboardSections {
		known[id] = true
	}
	seen := make(map[string]bool, len(defaultDashboardSections))
	out := make([]string, 0, len(defaultDashboardSections))
	repl := strings.NewReplacer(",", " ", ";", " ", "|", " ")
	for tok := range strings.FieldsSeq(repl.Replace(raw)) {
		key := strings.ToLower(strings.TrimSpace(tok))
		if key == "checklists" {
			key = "tasks"
		}
		if !known[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	for _, id := range defaultDashboardSections {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
