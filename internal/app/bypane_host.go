package app

import (
	"slices"

	"bright/internal/dispatch"
	"bright/internal/domain"
)

const pageByPane pageID = "by_pane"

func (a *App) openByPane() dispatch.Result {
	a.switchPage(pageByPane)
	return dispatch.Result{Message: "Page -> By pane"}
}

// byPaneInNavigation is false when the setting takes the page out of the page picker and the pins.
func (a *App) byPaneInNavigation() bool {
	return a.settingBool(domain.ByPanePageSetting, true)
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
	return string(id)
}
