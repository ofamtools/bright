package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	pageReleases      pageID = "releases"
	pageRelease       pageID = "release" // of one release, which opens from the others
	pageReleaseTiming pageID = "release_timing"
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

func (a *App) openReleaseTiming() dispatch.Result {
	if !a.ui.releaseTimingInNavigation() {
		return dispatch.Result{Message: "Release timing page is turned off (ui.release_timing_page)"}
	}
	a.switchPage(pageReleaseTiming)
	return dispatch.Result{Message: "Page -> Release timing"}
}

// releasesInNavigation is false when the setting takes the page out of the page picker, the pins
// and the tabs.
func (u *uiState) releasesInNavigation() bool { return u.settingBool(domain.ReleasesPageSetting, true) }

func (u *uiState) releaseTimingInNavigation() bool {
	return u.settingBool(domain.ReleaseTimingPageSetting, true)
}

func (a *App) releasesPickerItems() []picker.Item {
	var out []picker.Item
	if a.ui.releasesInNavigation() {
		out = append(out, picker.Item{
			ID: "page:" + string(pageReleases), Label: "⬢ Releases (Each Version and What It Brought)", Badge: a.pageKeyBadge(pageReleases),
			Detail: "How far the next version is, what is not out yet and why, and all versions before", Color: "sky",
		})
	}
	if a.ui.releaseTimingInNavigation() {
		out = append(out, picker.Item{
			ID: "page:" + string(pageReleaseTiming), Label: "⏱ Release timing (Duration, Wait vs Work & Retries)", Badge: a.pageKeyBadge(pageReleaseTiming),
			Detail: "Release & full-test timing history, wait vs work ratios, and step retry waterfall", Color: "amber",
		})
	}
	return out
}
