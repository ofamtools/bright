package app

import (
	"slices"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

const pageByPane pageID = "by_pane"

func (a *App) openByPane() dispatch.Result {
	a.switchPage(pageByPane)
	return dispatch.Result{Message: "Page -> By pane"}
}

// byPaneInNavigation is false when the setting takes the page out of the page picker and the pins.
func (u *uiState) byPaneInNavigation() bool {
	return u.settingBool(domain.ByPanePageSetting, true)
}

// byPaneStandardPage is true when By pane takes position 2 in standard navigation.
func (u *uiState) byPaneStandardPage() bool {
	return u.byPaneInNavigation() && u.settingBool(domain.ByPaneStandardPageSetting, true)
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
