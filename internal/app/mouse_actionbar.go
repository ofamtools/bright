package app

import (
	"context"

	"ofam.dev/mabuchii/internal/app/mousebar"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/actionbar"
	"ofam.dev/o-tui/screen"
)

func (a *App) mouseMode() actionbar.Mode {
	if !a.ui.mouseSettingEnabled() {
		return actionbar.ModeOff
	}
	return actionbar.ParseMode(a.ui.settingValue(domain.MouseModeSetting, string(actionbar.ModeDots)))
}

func (a *App) mouseHoverWanted() bool {
	return a.ui.mouseSettingEnabled() &&
		a.ui.settingBool(domain.MouseHoverSetting, true) &&
		(a.mouseMode() != actionbar.ModeOff || a.contextMenuOpen())
}

func (a *App) drawMouseBottomBar(x, y, sw int, pal render.Palette, facts domain.Facts) bool {
	mode := a.mouseMode()
	if mode == actionbar.ModeOff {
		return false
	}
	maxDots := a.ui.settingInt(domain.MouseBarMaxDotsSetting, 24)
	maxBtns := a.ui.settingInt(domain.MouseBarMaxButtonsSetting, 10)
	maxItems := maxDots
	if mode == actionbar.ModeButtons {
		maxItems = maxBtns
	}
	items := mousebar.BuildItems(a.hintBindings(facts), maxItems, a.catalog, a.bindingLabel)
	meter := a.activeContextMeter(facts)
	z, hasHover := a.mouse.Hovered()
	hoveredID, hoverInfo, menuHov, modeHov, ctxHov := mousebar.ResolveHover(
		z, hasHover, mode, items, meter, a.contextUsageDetails,
		a.ui.settingInt(domain.AgentContextWarnPctSetting, 60),
		a.ui.settingInt(domain.AgentContextCritPctSetting, 85),
	)
	if meter != nil {
		meter.Hovered = ctxHov
	}
	actionbar.Draw(
		a.screen.Core(),
		screen.Rect{X: x, Y: y, W: max(0, sw-x-1), H: 1},
		mode, items, hoveredID, hoverInfo, meter,
		mousebar.Style(mode, pal, menuHov, modeHov, maxDots, maxBtns),
		pal,
	)
	return true
}

func (a *App) clickMouseActionBarHit(z render.HitZone) bool {
	switch z.Kind {
	case actionbar.HitKindMenu:
		a.openRowContextMenu(-1, -1)
		return true
	case actionbar.HitKindModeToggle:
		a.toggleMouseMode()
		return true
	case actionbar.HitKindAction:
		if z.ID == "" {
			return false
		}
		a.executeBoundAction(z.ID, nil)
		return true
	case actionbar.HitKindContext:
		if z.ID != "" && z.ID != "context" {
			a.executeBoundAction("record.show", map[string]any{"kind": "pane", "id": z.ID})
		} else {
			a.switchPage(pageByPane)
		}
		return true
	default:
		return false
	}
}

func (a *App) toggleMouseMode() {
	next := string(actionbar.ModeButtons)
	label := "Mouse Mode: Action Buttons"
	if a.mouseMode() == actionbar.ModeButtons {
		next = string(actionbar.ModeDots)
		label = "Mouse Mode: Action Dots + Hover Readout"
	}
	if a.store != nil {
		_, _ = a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.MouseModeSetting}, "value", next)
		a.reloadCache()
	}
	a.ui.setStatus(label, false)
}

func (a *App) openContextualActionsMenu(facts domain.Facts) {
	var allSpecs []catalog.ActionSpec
	if a.catalog != nil {
		allSpecs = a.allActions()
	}
	items := mousebar.BuildMenuPickerItems(
		a.hintBindings(facts),
		a.overlayActionsList(facts),
		allSpecs,
		a.catalog,
		a.bindingLabel,
		a.actionKey,
	)
	a.openPickerWith(picker.Ask{
		Title:  "Contextual Actions (···)",
		Hint:   "Every action valid for this screen and focused item",
		Items:  items,
		Insert: true,
	}, false, false, func(chosen picker.Item) {
		if chosen.ID != "" {
			a.executeBoundAction(chosen.ID, nil)
		}
	})
}
