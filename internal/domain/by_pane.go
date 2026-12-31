package domain

// ByPanePageSetting shows the Panes page (formerly By pane) in the page picker and the page pins.
// ByPaneStandardPageSetting puts Panes as a standard page at position 2 in navigation.
// PanesReplacesAgentsSetting replaces the Agents page with Panes across navigation and pane jumps.
// AlwaysShowAgentsInNavSetting keeps Agents visible and openable in navigation alongside Panes.
// ByPaneTerminalDrawerSetting allows opening the selected pane's live terminal as a drawer right on Panes.
// ByPaneConvoZoomSetting enables Conversation visibility detection and zoom-in/zoom-out on Panes.
const (
	ByPanePageSetting            = "ui.by_pane_page"
	ByPaneStandardPageSetting    = "ui.by_pane_standard_page"
	PanesReplacesAgentsSetting   = "ui.panes_replaces_agents"
	AlwaysShowAgentsInNavSetting = "ui.always_show_agents_in_nav"
	ByPaneTerminalDrawerSetting  = "ui.by_pane_terminal_drawer"
	ByPaneConvoZoomSetting       = "ui.by_pane_convo_zoom"
)

// ByPaneAllLanesSetting lists every lane and task of a pane on By pane, not only the one it is
// on now. ByPaneTopicRowsSetting shows its topics as rows that open, not as a row of badges.
const (
	ByPaneAllLanesSetting  = "ui.by_pane_all_lanes"
	ByPaneTopicRowsSetting = "ui.by_pane_topic_rows"
)

// ByPaneTopicsSetting shows what each exchange is about on By pane, and TopicsPageSetting the
// Topics page in the page picker and the page pins.
// ByPaneSimplifyTabsSetting shows only Live for shell/terminal panes and only Overview for agent
// panes on Panes (dynamically upgrading a shell if an agent harness or turns appear).
const (
	ByPaneTopicsSetting       = "ui.by_pane_topics"
	TopicsPageSetting         = "ui.topics_page"
	ByPaneSimplifyTabsSetting = "bypane.simplify_tabs"
)
