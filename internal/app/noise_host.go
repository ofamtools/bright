package app

import (
	"cmp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

const pageNoise pageID = domain.NoisePage

// noiseTitle is the name of the page for what others want. The owner sets it; its id, action and
// settings keep the plain word.
func (u *uiState) noiseTitle() string {
	return cmp.Or(strings.TrimSpace(u.settingValue(domain.NoiseTitleSetting, "")), domain.NoiseTitle)
}

func (a *App) openNoise() dispatch.Result {
	if !a.ui.noiseInNavigation() {
		return dispatch.Result{Message: "That page is off (setting " + domain.NoisePageSetting + ")"}
	}
	a.switchPage(pageNoise)
	return dispatch.Result{Message: "Page -> " + a.ui.noiseTitle()}
}

// noiseInNavigation is false when a setting takes the page away. Without the reader of pull
// requests it has nothing to show yet.
func (u *uiState) noiseInNavigation() bool {
	return u.settingBool(domain.NoisePageSetting, true) && u.pullsInNavigation()
}

// wantCounts are the things that need the owner on that page, and how many of them are new.
func (u *uiState) wantCounts() (waiting, fresh int) {
	if !u.noiseInNavigation() {
		return 0, 0
	}
	for _, w := range domain.PullWants(u.cachedPulls(), domain.PullSizes(u.settingValue(domain.PullsSizesSetting, "")), time.Now()) {
		if w.Group == domain.WantNeedsYou && w.Away == "" {
			waiting++
			if w.New {
				fresh++
			}
		}
	}
	return waiting, fresh
}
