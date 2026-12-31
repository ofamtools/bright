package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageDashboard pageID = "dashboard"

// dashboardInNavigation is false when the setting takes the page out of the lists of pages.
func (u *uiState) dashboardInNavigation() bool {
	return u.settingBool(domain.DashboardPageSetting, true)
}

func (a *App) openDashboard() dispatch.Result {
	if !a.ui.dashboardInNavigation() {
		return dispatch.Result{Message: "The Dashboard is off (" + domain.DashboardPageSetting + ")"}
	}
	a.switchPage(pageDashboard)
	if a.ui.settingBool(domain.DashboardOmniComposerSetting, true) && a.ui.settingBool(domain.DashboardOmniFocusOnOpenSetting, false) {
		a.tell(pageDashboard, dashboard.Act("compose", ""))
	}
	return dispatch.Result{Message: "Page -> Dashboard"}
}

// dashboardCommands is what each action tells the page.
var dashboardCommands = map[string]page.Intent{
	"ui.dashboard.quick_add":        dashboard.Act("add", ""),
	"ui.dashboard.open":             dashboard.Act("open", ""),
	"ui.dashboard.next_page":        dashboard.Turn(1),
	"ui.dashboard.prev_page":        dashboard.Turn(-1),
	"ui.dashboard.toggle_noise":     dashboard.Act("noise", ""),
	"ui.dashboard.toggle_read":      dashboard.Act("read", ""),
	"ui.dashboard.toggle_inspector": dashboard.Act("inspector", ""),
	"ui.dashboard.inspector_down":   dashboard.ScrollInspector(3),
	"ui.dashboard.inspector_up":     dashboard.ScrollInspector(-3),
	"ui.dashboard.prompt_pane":      dashboard.Act("prompt", ""),
	"ui.dashboard.cancel":           dashboard.Act("cancel", ""),
	"ui.dashboard.retry":            dashboard.Act("retry", ""),
}

// dashboardAction opens the page first when another program calls the action from elsewhere.
func (a *App) dashboardAction(action string, args map[string]any) dispatch.Result {
	if action == "ui.dashboard.omni_submit" {
		return a.executeDashboardOmni(domain.FormatValue(args["text"]))
	}
	if action == "ui.dashboard.focus_composer" {
		return a.focusDashboardOmniComposer()
	}
	if !a.ui.onPage(pageDashboard) {
		if res := a.openDashboard(); !a.ui.onPage(pageDashboard) {
			return res
		}
	}
	if in, ok := dashboardCommands[action]; ok {
		a.tell(pageDashboard, in)
		return dispatch.Result{}
	}
	if list := domain.FormatValue(args["list"]); list != "" {
		a.tell(pageDashboard, dashboard.Act("focus_list", list))
	}
	if which := domain.FormatValue(args["checklist"]); which != "" {
		a.tell(pageDashboard, dashboard.Checklist(which))
	}
	if action == "ui.dashboard.filter" {
		a.tell(pageDashboard, dashboard.Act("filter", domain.FormatValue(args["filter"])))
	}
	return dispatch.Result{}
}

func (u *uiState) dashboardPickerItems() []picker.Item {
	if !u.dashboardInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageDashboard), Label: "◈ Dashboard (Everything on One Page)", Badge: "page",
		Detail: "Gauges, agent tasks, questions, tasks, panes, pipelines, links, helpers and prompts", Color: "teal",
	}}
}
