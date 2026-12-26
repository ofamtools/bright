package app

import (
	"cmp"
	"strings"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
)

const pageNoise pageID = domain.NoisePage

// noiseTitle is the name of the page for what others want. The owner sets it; its id, action and
// settings keep the plain word.
func (a *App) noiseTitle() string {
	return cmp.Or(strings.TrimSpace(a.ui.settingValue(domain.NoiseTitleSetting, "")), domain.NoiseTitle)
}

func (a *App) openNoise() dispatch.Result {
	if !a.noiseInNavigation() {
		return dispatch.Result{Message: "That page is off (setting " + domain.NoisePageSetting + ")"}
	}
	a.switchPage(pageNoise)
	return dispatch.Result{Message: "Page -> " + a.noiseTitle()}
}

// noiseInNavigation is false when a setting takes the page away. Without the reader of pull
// requests it has nothing to show yet.
func (a *App) noiseInNavigation() bool {
	return a.settingBool(domain.NoisePageSetting, true) && a.pullsInNavigation()
}

// wantCounts are the things that need the owner on that page, and how many of them are new.
func (a *App) wantCounts() (waiting, fresh int) {
	if !a.noiseInNavigation() {
		return 0, 0
	}
	for _, w := range domain.PullWants(a.ui.cachedPulls(), domain.PullSizes(a.ui.settingValue(domain.PullsSizesSetting, "")), time.Now()) {
		if w.Group == domain.WantNeedsYou && w.Away == "" {
			waiting++
			if w.New {
				fresh++
			}
		}
	}
	return waiting, fresh
}
