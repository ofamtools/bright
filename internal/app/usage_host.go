package app

import (
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageUsage pageID = "usage"

func (a *App) openUsage() dispatch.Result {
	a.switchPage(pageUsage)
	return dispatch.Result{Message: "Page -> Usage"}
}

// usageInNavigation is false when the setting hides Usage from the page picker and page pins.
func (u *uiState) usageInNavigation() bool {
	return u.settingBool(domain.UsageDashboardPageSetting, true)
}

func (u *uiState) usagePickerItems() []picker.Item {
	if !u.usageInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID:     "page:" + string(pageUsage),
		Label:  "◔ Usage (Provider Quota, Tokens & Inspector)",
		Badge:  "page",
		Detail: "Live AI provider usage dashboard with KPI cards, quota progress bars, and full inspector",
		Color:  "cyan",
	}}
}
