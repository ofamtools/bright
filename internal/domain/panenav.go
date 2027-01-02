package domain

import "strings"

// Settings controlling border-crossing motions, nested pane navigation, dispatched slot collapsing,
// simplified stage tabs, closed pane card view collapsing, and automatic read-state clearing.
const (
	MotionCrossBordersSetting            = "ui.motion_cross_borders"
	NestedPaneNavSetting                 = "ui.nested_pane_nav"
	NestedPaneNavDualRailSetting         = "ui.nested_pane_nav_dual_rail"
	SideNavPagesAccordionSetting         = "ui.side_nav_pages_accordion"
	SideNavActiveFirstSetting            = "ui.side_nav_active_first"
	SideTabsPreviewSetting               = "ui.side_tabs_preview"
	AgentsCollapseDispatchedPanesSetting = "ui.agents_collapse_dispatched_panes"
	AgentsSimplifyTabsSetting            = "agents.simplify_tabs"
	PaneCardSkipClosedViewSetting        = "ui.pane_card_skip_closed_view"
	LivePaneAutoReadSetting              = "ui.live_pane_auto_read"
	ViewAutoReadSetting                  = "ui.view_auto_read"
	ReplyAdvancesToLatestTurnSetting     = "ui.reply_advances_to_latest_turn"
)

// IsFinishedUnreadTurn reports whether a turn record is a completed non-shell agent turn
// that the owner has not read yet.
func IsFinishedUnreadTurn(tr Record) bool {
	if tr.Kind != "turn" || tr.BoolProp("archived") || !tr.BoolProp("unread") || IsShellHarness(tr.StringProp("harness")) {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(tr.StringProp("status")))
	if st == "working" || st == "running" {
		return false
	}
	if st == "done" || st == "answered" {
		return true
	}
	return TurnHasAnswer(tr)
}

// IsUnreadPaneSummaryReport reports whether rec is an active, unread pane-scoped summary_report
// belonging to paneID.
func IsUnreadPaneSummaryReport(rec Record, paneID string) bool {
	return rec.Kind == "summary_report" && paneID != "" && !rec.BoolProp("archived") && !rec.BoolProp("read") &&
		strings.EqualFold(strings.TrimSpace(rec.StringProp("sourceKind")), "pane") &&
		strings.TrimSpace(rec.StringProp("sourceId")) == paneID
}
