package app

import (
	"slices"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/agents"
)

const pageByPane pageID = "by_pane"

func (a *App) openByPane() dispatch.Result {
	a.switchPage(pageByPane)
	return dispatch.Result{Message: "Page -> Panes"}
}

// byPaneInNavigation is false when the setting takes the page out of the page picker and the pins.
func (u *uiState) byPaneInNavigation() bool {
	return u.settingBool(domain.ByPanePageSetting, true)
}

// byPaneStandardPage is true when Panes takes position 2 in standard navigation.
func (u *uiState) byPaneStandardPage() bool {
	return u.byPaneInNavigation() && u.settingBool(domain.ByPaneStandardPageSetting, true)
}

// panesReplacesAgents is true when Panes (by_pane) replaces the legacy Agents page.
func (u *uiState) panesReplacesAgents() bool {
	return u.byPaneInNavigation() && u.settingBool(domain.PanesReplacesAgentsSetting, true)
}

// alwaysShowAgentsInNav keeps Agents visible and openable in navigation alongside Panes.
func (u *uiState) alwaysShowAgentsInNav() bool {
	return u.settingBool(domain.AlwaysShowAgentsInNavSetting, true)
}

// panesPage returns the active panes workspace page (Panes by default, or legacy Agents on opt-out).
func (u *uiState) panesPage() pageID {
	if u.panesReplacesAgents() {
		return pageByPane
	}
	return pageAgents
}

func (a *App) focusPanePage(paneID string, live bool) pageID {
	target := a.ui.panesPage()
	if paneID != "" {
		a.tell(target, agents.Jump(paneID))
	}
	if live {
		a.tell(target, agents.Terminals())
	}
	return target
}

// standardMainPages returns the ordered core pages for the current settings.
func (u *uiState) standardMainPages() []mainPage {
	raw := domain.StandardMainPages(func(id string) bool { return u.settingBool(id, true) })
	out := make([]mainPage, 0, len(raw))
	for _, p := range raw {
		out = append(out, mainPage{id: pageID(p.ID), num: p.Key, label: p.Title})
	}
	return out
}

// pageName is how the status line names a page: the label of its pin, or else its id.
func pageName(id pageID) string {
	for _, aux := range pinnableAuxPages {
		if aux.id == id {
			return aux.label
		}
	}
	for _, main := range pageOrder {
		if main.id == id {
			return main.label
		}
	}
	for _, tab := range append(slices.Clone(workTabs), pipelineTabs...) {
		if tab.id == id {
			return tab.label
		}
	}
	if id == pageResult {
		return "Result"
	}
	if id == pageRelease {
		return "Release"
	}
	if id == pageProject {
		return "Project Review"
	}
	return string(id)
}
