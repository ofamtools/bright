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
	// DashboardAgentTaskStatusBadgeSetting shows a high-contrast status badge pill on line 1 of
	// each row of the Agent tasks box on the Dashboard.
	DashboardAgentTaskStatusBadgeSetting = "ui.dashboard_agent_task_status_badge"
	// DashboardNeedsYouIncludeAgentTasksSetting includes Agent tasks waiting on you (needs_you /
	// blocked) in the Dashboard top 'need you' scoreboard tile alongside waiting panes and open
	// decisions.
	DashboardNeedsYouIncludeAgentTasksSetting = "ui.dashboard_needs_you_include_agent_tasks"
	// DashboardSectionOrderSetting controls the order of section cards on the Dashboard as a
	// comma-separated list of section keys. Omitted sections are appended in default fallback order.
	DashboardSectionOrderSetting = "ui.dashboard_section_order"
	// DashboardVisibleSectionsSetting selects which section cards appear on the Dashboard as a
	// comma-separated list of section keys. Empty shows the default 8 sections in
	// ui.dashboard_section_order.
	DashboardVisibleSectionsSetting = "ui.dashboard_visible_sections"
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
	// DashboardAgentTasksSortSetting controls how active Agent tasks sort on the Dashboard:
	// DashboardAgentTasksSortNewest ("newest": active Needs input & Running share rank 1 sorted
	// newest-first) or DashboardAgentTasksSortStatus ("status": Needs input rank 0 ahead of Running).
	DashboardAgentTasksSortSetting = "ui.dashboard_agent_tasks_sort"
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
	// DashboardScoreboardCenteredSetting places Dashboard scoreboard labels and details below the
	// figures and center-aligns each tile. Off: renders labels beside the figures.
	DashboardScoreboardCenteredSetting = "ui.dashboard_scoreboard_centered"
	// DashboardScoreboardModeSetting selects the Dashboard top scoreboard layout:
	// DashboardScoreboardActive ("active": 8 live active-work tiles) or DashboardScoreboardLegacy
	// ("legacy": previous 6 attention/flow tiles).
	DashboardScoreboardModeSetting = "ui.dashboard_scoreboard_mode"
	// DashboardScoreboardTilesSetting selects which tiles appear in the active Dashboard scoreboard
	// and in what order, as a comma-separated list of tile keys.
	DashboardScoreboardTilesSetting = "ui.dashboard_scoreboard_tiles"
	// DashboardUnreadBoxSetting includes the dedicated Unread box on the Dashboard by default.
	// Off: omits the Unread box unless ui.dashboard_visible_sections explicitly includes unread.
	DashboardUnreadBoxSetting = "ui.dashboard_unread_box"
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
	// DashboardOmniComposerLinesSetting is the minimum visible body line height of the centered
	// Dashboard One-Prompt Omni-Composer textarea, from 1 to 12.
	DashboardOmniComposerLinesSetting = "ui.dashboard_omni_composer_lines"
	// DashboardOmniFocusOnOpenSetting automatically focuses the Dashboard Omni-Composer in
	// Insert mode whenever opening the Dashboard page.
	DashboardOmniFocusOnOpenSetting = "ui.dashboard_omni_focus_on_open"
)

const (
	// DefaultDashboardSectionOrder is the default Dashboard card order, placing the Unread box
	// first followed by Agent tasks, Questions, Panes, Flows, Tasks, Links, Helpers, and Prompts.
	DefaultDashboardSectionOrder = "unread,agents,questions,panes,flows,tasks,links,helpers,prompts"

	// DashboardScoreboardActive is the default 8-tile active-work Dashboard scoreboard mode.
	DashboardScoreboardActive = "active"
	// DashboardScoreboardLegacy restores the prior 6-tile Dashboard scoreboard mode.
	DashboardScoreboardLegacy = "legacy"
	// DefaultDashboardScoreboardTiles is the default order of the 8 active scoreboard tiles.
	DefaultDashboardScoreboardTiles = "panes,tasks,lanes,pipelines,releases,helpers,decisions,unread"

	// DashboardChecklists lists the checklists, and one of them can be opened.
	DashboardChecklists = "checklists"
	// DashboardTasks lists all tasks as one tree.
	DashboardTasks = "tasks"

	// DashboardAgentTaskRecords lists the work that was found in the prompts.
	DashboardAgentTaskRecords = "agent_tasks"
	// DashboardTurns lists the newest exchange of each pane.
	DashboardTurns = "turns"

	// DashboardAgentTasksSortNewest sorts all active agent tasks strictly newest-first.
	DashboardAgentTasksSortNewest = "newest"
	// DashboardAgentTasksSortStatus sorts Needs input ahead of Running (legacy).
	DashboardAgentTasksSortStatus = "status"
)

var defaultDashboardSections = []string{"unread", "agents", "questions", "panes", "flows", "tasks", "links", "helpers", "prompts"}

var allDashboardSections = []string{
	"unread", "agents", "questions", "panes", "flows", "tasks", "links", "helpers", "prompts",
	"turns", "new_from_agents", "topics",
}

var defaultDashboardScoreboardTiles = []string{
	"panes", "tasks", "lanes", "pipelines", "releases", "helpers", "decisions", "unread",
}

// ParseDashboardScoreboardTiles normalizes a configured Dashboard scoreboard tile list into
// deduplicated known tile keys. Unknown keys are ignored, and empty or all-unknown input falls
// back to the default 8 active scoreboard tiles.
func ParseDashboardScoreboardTiles(raw string) []string {
	known := make(map[string]bool, len(defaultDashboardScoreboardTiles))
	for _, id := range defaultDashboardScoreboardTiles {
		known[id] = true
	}
	seen := make(map[string]bool, len(defaultDashboardScoreboardTiles))
	out := make([]string, 0, len(defaultDashboardScoreboardTiles))
	repl := strings.NewReplacer(",", " ", ";", " ", "|", " ")
	for tok := range strings.FieldsSeq(repl.Replace(raw)) {
		key := strings.ToLower(strings.TrimSpace(tok))
		if !known[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	if len(out) == 0 {
		return append([]string(nil), defaultDashboardScoreboardTiles...)
	}
	return out
}

// DashboardVisibleIncludes reports whether visibleRaw explicitly names section id.
func DashboardVisibleIncludes(visibleRaw, id string) bool {
	if strings.TrimSpace(visibleRaw) == "" {
		return false
	}
	want := normalizeDashboardSectionKey(id)
	repl := strings.NewReplacer(",", " ", ";", " ", "|", " ")
	for tok := range strings.FieldsSeq(repl.Replace(visibleRaw)) {
		if normalizeDashboardSectionKey(tok) == want {
			return true
		}
	}
	return false
}

func normalizeDashboardSectionKey(tok string) string {
	switch strings.ToLower(strings.TrimSpace(tok)) {
	case "checklists":
		return "tasks"
	case "lanes", "pipelines":
		return "flows"
	case "new", "pages", "new_pages", "agent_pages", "new-from-agents":
		return "new_from_agents"
	default:
		return strings.ToLower(strings.TrimSpace(tok))
	}
}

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
		key := normalizeDashboardSectionKey(tok)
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

// ResolveDashboardSections computes the ordered list of visible Dashboard section keys from
// ui.dashboard_visible_sections and ui.dashboard_section_order. When visibleRaw is empty, it
// returns ParseDashboardSectionOrder(orderRaw) (exact default 8 sections). Otherwise it parses
// visibleRaw across all 11 supported section keys (accepting aliases like checklists->tasks,
// lanes->flows, new/pages->new_from_agents), honors non-default orderRaw relative order first and
// remaining visible keys in visibleRaw order, and falls back to ParseDashboardSectionOrder(orderRaw)
// if visibleRaw resolves to no valid keys so the Dashboard is never blank.
func ResolveDashboardSections(visibleRaw, orderRaw string) []string {
	if strings.TrimSpace(visibleRaw) == "" {
		return ParseDashboardSectionOrder(orderRaw)
	}
	known := make(map[string]bool, len(allDashboardSections))
	for _, id := range allDashboardSections {
		known[id] = true
	}
	repl := strings.NewReplacer(",", " ", ";", " ", "|", " ")
	parseKnown := func(raw string) []string {
		seen := make(map[string]bool, len(allDashboardSections))
		out := make([]string, 0, len(allDashboardSections))
		for tok := range strings.FieldsSeq(repl.Replace(raw)) {
			key := normalizeDashboardSectionKey(tok)
			if !known[key] || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key)
		}
		return out
	}
	visible := parseKnown(visibleRaw)
	if len(visible) == 0 {
		return ParseDashboardSectionOrder(orderRaw)
	}
	orderTokens := parseKnown(orderRaw)
	if len(orderTokens) == 0 || isDefaultDashboardOrder(orderTokens) {
		return visible
	}
	inVisible := make(map[string]bool, len(visible))
	for _, id := range visible {
		inVisible[id] = true
	}
	seen := make(map[string]bool, len(visible))
	out := make([]string, 0, len(visible))
	for _, id := range orderTokens {
		if inVisible[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range visible {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func isDefaultDashboardOrder(tokens []string) bool {
	if len(tokens) != len(defaultDashboardSections) {
		return false
	}
	for i, id := range defaultDashboardSections {
		if tokens[i] != id {
			return false
		}
	}
	return true
}
