package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	pageReleases pageID = "releases"
	pageRelease  pageID = "release" // of one release, which opens from the others
)

// releaseTab is the page for a release whose home is the tab Releases: its own page, unless the setting
// says that releases have none.
func (u *uiState) releaseTab() pageID {
	if u.settingBool(domain.WhatsNewReleaseSetting, true) {
		return pageRelease
	}
	return u.shownPage(pageReleases)
}

// shownRelease is the release that its page shows.
func (a *App) shownRelease() domain.Ref {
	f, _ := a.factsOf(pageRelease)
	return domain.Ref{Kind: "release", ID: f.Extra["shown"]}
}

func (a *App) openReleases() dispatch.Result {
	a.switchPage(pageReleases)
	return dispatch.Result{Message: "Page -> Releases"}
}

// releasesInNavigation is false when the setting takes the page out of the page picker, the pins
// and the tabs.
func (u *uiState) releasesInNavigation() bool { return u.settingBool(domain.ReleasesPageSetting, true) }

func (u *uiState) releasesPickerItems() []picker.Item {
	if !u.releasesInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageReleases), Label: "⬢ Releases (Each Version and What It Brought)", Badge: "g Z",
		Detail: "How far the next version is, what is not out yet and why, and all versions before", Color: "sky",
	}}
}
