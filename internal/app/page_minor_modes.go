package app

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

type pageMinorState uint8

const (
	pageMinorNone pageMinorState = iota
	pageMinorEnabled
	pageMinorDisabled
)

// pageMinorOverride reports whether the store holds an explicit enabled or disabled
// `binding` record in `minor.page.<id>` matching keyName in normal mode.
// Used by pageKey and help projection so user overrides and disables in `minor.page.<id>`
// take precedence over hardcoded hosted Spec().Keys (including KeysFirst: true pages).
// `when` guards are judged against factsNow, which is only called when a record has one.
func (a *App) pageMinorOverride(id pageID, keyName string, factsNow func() domain.Facts) pageMinorState {
	if id == "" || keyName == "" || !a.ui.settingBool(store.PageMinorModesSetting, true) {
		return pageMinorNone
	}
	wantMode := "minor.page." + string(id)
	if a.ui.isPageMinorModeDisabled(wantMode) {
		return pageMinorNone
	}
	normKey := strings.Join(strings.Fields(strings.TrimSpace(keyName)), " ")
	if normKey == "" {
		return pageMinorNone
	}
	var (
		factsLoaded bool
		facts       domain.Facts
		hasDisabled bool
	)
	for _, rec := range a.ui.listOf("binding") {
		if rec.BoolProp("archived") {
			continue
		}
		if strings.TrimSpace(rec.StringProp("mode")) != wantMode {
			continue
		}
		recKey := strings.Join(strings.Fields(strings.TrimSpace(rec.StringProp("key"))), " ")
		if recKey != normKey {
			continue
		}
		if when := strings.TrimSpace(rec.StringProp("when")); when != "" {
			if !factsLoaded {
				facts = factsNow()
				factsLoaded = true
			}
			if !keymap.EvalWhen(when, facts) {
				continue
			}
		}
		enabled := true
		if en, ok := rec.Props["enabled"].(bool); ok {
			enabled = en
		}
		if enabled {
			if strings.TrimSpace(rec.StringProp("action")) != "" {
				return pageMinorEnabled
			}
			continue
		}
		hasDisabled = true
	}
	if hasDisabled {
		return pageMinorDisabled
	}
	return pageMinorNone
}

// isPageMinorModeDisabled reports whether the named `minor.page.*` mode record exists
// in the store and has been explicitly disabled (`enabled: false`).
func (u *uiState) isPageMinorModeDisabled(modeID string) bool {
	if !keymap.IsPageMinorMode(modeID) {
		return false
	}
	for _, m := range u.listOf("mode") {
		if m.ID == modeID {
			return !m.BoolProp("enabled")
		}
	}
	return false
}
