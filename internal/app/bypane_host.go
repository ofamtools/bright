package app

import (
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
