package domain

// ByPanePageSetting shows the By pane page in the page picker and the page pins.
// ByPaneStandardPageSetting puts By pane as a standard page at position 2 in navigation.
// ByPaneTerminalDrawerSetting allows opening the selected pane's live terminal as a drawer right on By pane.
const (
	ByPanePageSetting           = "ui.by_pane_page"
	ByPaneStandardPageSetting   = "ui.by_pane_standard_page"
	ByPaneTerminalDrawerSetting = "ui.by_pane_terminal_drawer"
)

// ByPaneAllLanesSetting lists every lane and task of a pane on By pane, not only the one it is
// on now. ByPaneTopicRowsSetting shows its topics as rows that open, not as a row of badges.
const (
	ByPaneAllLanesSetting  = "ui.by_pane_all_lanes"
	ByPaneTopicRowsSetting = "ui.by_pane_topic_rows"
)

// ByPaneTopicsSetting shows what each exchange is about on By pane, and TopicsPageSetting the
// Topics page in the page picker and the page pins.
const (
	ByPaneTopicsSetting = "ui.by_pane_topics"
	TopicsPageSetting   = "ui.topics_page"
)
