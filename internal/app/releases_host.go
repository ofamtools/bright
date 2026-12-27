package app

import (
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page/picker"
)

const pageReleases pageID = "releases"

func (a *App) openReleases() dispatch.Result {
	a.switchPage(pageReleases)
	return dispatch.Result{Message: "Page -> Releases"}
}

// releasesInNavigation is false when the setting takes the page out of the page picker, the pins
// and the tabs.
func (a *App) releasesInNavigation() bool { return a.settingBool(domain.ReleasesPageSetting, true) }

func (a *App) releasesPickerItems() []picker.Item {
	if !a.releasesInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageReleases), Label: "⬢ Releases (Each Version and What It Brought)", Badge: "g Z",
		Detail: "How far the next version is, what is not out yet and why, and all versions before", Color: "sky",
	}}
}
