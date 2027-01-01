package app

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/app/mousebar"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/actionbar"
	"ofam.dev/o-tui/pill"
	"ofam.dev/o-tui/screen"
)

func (a *App) mouseModeSetting() string {
	if !a.ui.mouseSettingEnabled() {
		return "off"
	}
	raw := strings.ToLower(strings.TrimSpace(a.ui.settingValue(domain.MouseModeSetting, "menu")))
	switch raw {
	case "buttons", "button", "full":
		return "buttons"
	case "off", "none", "false":
		return "off"
	default:
		// "menu" (default) and legacy "dots" render the clean ··· menu trigger without bottom-bar dots.
		return "menu"
	}
}

func (a *App) mouseMode() actionbar.Mode {
	if a.mouseModeSetting() == "buttons" {
		return actionbar.ModeButtons
	}
	return actionbar.ModeOff
}

// mouseHoverWanted enables SGR 1003h hover tracking strictly on demand: while the
// popped-up ··· Context Menu is open, or while expanded Buttons mode is active.
// Normal browsing in default "menu" mode runs with zero 1003h mouse-motion traffic.
func (a *App) mouseHoverWanted() bool {
	return a.ui.mouseSettingEnabled() &&
		a.ui.settingBool(domain.MouseHoverSetting, true) &&
		(a.contextMenuOpen() || a.mouseMode() == actionbar.ModeButtons)
}

// drawMouseBottomBar paints expanded Buttons mode when ui.mouse_mode=buttons (returning true
// to take over the bottom bar), or paints the leading ··· button in default "menu" mode
// (returning false so classic key hints + right-aligned context meter render beside it).
func (a *App) drawMouseBottomBar(x, y, sw int, pal render.Palette, facts domain.Facts) (int, bool) {
	setting := a.mouseModeSetting()
	if setting == "off" {
		return x, false
	}
	if setting == "menu" {
		if x < sw-8 {
			end := pill.Draw(a.screen.Core(), x, y, sw-1, pill.Pill{
				Label: "···",
				Tone:  "violet",
				Hit:   screen.HitZone{Scope: "shell", Kind: actionbar.HitKindMenu, ID: "menu"},
			}, pill.Style{Variant: pill.VariantButton, Bold: true, RowBG: pal.Surface}, pal)
			if end > x {
				x = end + 2
			}
		}
		return x, false
	}

	// Expanded Buttons mode.
	maxBtns := a.ui.settingInt(domain.MouseBarMaxButtonsSetting, 10)
	items := mousebar.BuildItems(a.hintBindings(facts), maxBtns, a.catalog, a.bindingLabel)
	meter := a.activeContextMeter(facts)
	z, hasHover := a.mouse.Hovered()
	hoveredID, hoverInfo, menuHov, modeHov, ctxHov := mousebar.ResolveHover(
		z, hasHover, actionbar.ModeButtons, items, meter, a.contextUsageDetails,
		a.ui.settingInt(domain.AgentContextWarnPctSetting, 60),
		a.ui.settingInt(domain.AgentContextCritPctSetting, 85),
	)
	if meter != nil {
		meter.Hovered = ctxHov
	}
	actionbar.Draw(
		a.screen.Core(),
		screen.Rect{X: x, Y: y, W: max(0, sw-x-1), H: 1},
		actionbar.ModeButtons, items, hoveredID, hoverInfo, meter,
		mousebar.Style(actionbar.ModeButtons, pal, menuHov, modeHov, 0, maxBtns),
		pal,
	)
	return sw, true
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
	next := "buttons"
	label := "Mouse Mode: Action Buttons"
	if a.mouseModeSetting() == "buttons" {
		next = "menu"
		label = "Mouse Mode: Context Menu (···)"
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
