package domain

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
)

const (
	// DashboardChecklists lists the checklists, and one of them can be opened.
	DashboardChecklists = "checklists"
	// DashboardTasks lists all tasks as one tree.
	DashboardTasks = "tasks"

	// DashboardAgentTaskRecords lists the work that was found in the prompts.
	DashboardAgentTaskRecords = "agent_tasks"
	// DashboardTurns lists the newest exchange of each pane.
	DashboardTurns = "turns"
)
