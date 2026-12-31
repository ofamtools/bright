package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-agentkit/transcript"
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
		a.mouseMode() != actionbar.ModeOff &&
		a.ui.settingBool(domain.MouseHoverSetting, true)
}

func (a *App) drawMouseBottomBar(x, y, sw int, pal render.Palette, facts domain.Facts) bool {
	mode := a.mouseMode()
	if mode == actionbar.ModeOff {
		return false
	}
	items := a.mouseActionItems(facts)
	meter := a.activeContextMeter(facts)
	hoveredID, hoverInfo, menuHov, modeHov, ctxHov := a.resolveHoverInfo(items, meter)
	if meter != nil {
		meter.Hovered = ctxHov
	}
	toggleLabel := "● Dots"
	if mode == actionbar.ModeButtons {
		toggleLabel = "▤ Btns"
	}
	actionbar.Draw(
		a.screen.Core(),
		screen.Rect{X: x, Y: y, W: max(0, sw-x-1), H: 1},
		mode,
		items,
		hoveredID,
		hoverInfo,
		meter,
		actionbar.Style{
			Scope:             "shell",
			RowBG:             pal.Surface,
			MenuLabel:         "···",
			MenuHit:           screen.HitZone{Scope: "shell", Kind: actionbar.HitKindMenu, ID: "menu"},
			MenuHovered:       menuHov,
			ModeToggleLabel:   toggleLabel,
			ModeToggleHit:     screen.HitZone{Scope: "shell", Kind: actionbar.HitKindModeToggle, ID: string(mode)},
			ModeToggleHovered: modeHov,
			IdleHoverPrompt:   "Hover a dot or click ··· for contextual actions",
			MaxDots:           a.ui.settingInt(domain.MouseBarMaxDotsSetting, 24),
			MaxButtons:        a.ui.settingInt(domain.MouseBarMaxButtonsSetting, 10),
		},
		pal,
	)
	return true
}

func (a *App) mouseActionItems(facts domain.Facts) []actionbar.Item {
	maxItems := max(
		a.ui.settingInt(domain.MouseBarMaxDotsSetting, 24),
		a.ui.settingInt(domain.MouseBarMaxButtonsSetting, 10),
	)
	seen := make(map[string]bool, maxItems)
	var out []actionbar.Item

	addAction := func(actionID, key, label, desc, mode string) {
		if actionID == "" || seen[actionID] || len(out) >= maxItems {
			return
		}
		if a.catalog != nil {
			if sp, ok := a.catalog.Get(actionID); ok {
				if label == "" {
					label = cmp.Or(sp.ShortLabel, sp.Title, domain.HumanName(sp.Verb))
				}
				if desc == "" {
					desc = sp.Description
				}
			}
		}
		label = cmp.Or(strings.TrimSpace(label), domain.HumanName(actionID))
		if desc == "" {
			desc = label
		}
		glyph, tone := actionGlyphAndTone(actionID, mode)
		seen[actionID] = true
		out = append(out, actionbar.Item{
			ID:          actionID,
			Label:       label,
			Description: desc,
			Key:         key,
			Glyph:       glyph,
			Tone:        tone,
			Hit: screen.HitZone{
				Scope: "shell",
				Kind:  actionbar.HitKindAction,
				ID:    actionID,
				Index: len(out),
			},
		})
	}

	// 1. Prioritize active minor-mode bindings (focused record & current page actions).
	bindings := a.hintBindings(facts)
	for _, b := range bindings {
		if strings.HasPrefix(b.Mode, "minor.") {
			addAction(b.Action, b.Key, a.bindingLabel(b), "", b.Mode)
		}
	}
	// 2. Remaining contextual keymap bindings for this moment.
	for _, b := range bindings {
		if !strings.HasPrefix(b.Mode, "minor.") {
			addAction(b.Action, b.Key, a.bindingLabel(b), "", b.Mode)
		}
	}
	// 3. Fill from overlay contextual actions list (actions without a direct 1-key binding).
	for _, sp := range a.overlayActionsList(facts) {
		if len(out) >= maxItems {
			break
		}
		addAction(sp.ID, a.actionKey(sp.ID, sp.DefaultKey), cmp.Or(sp.ShortLabel, sp.Title), sp.Description, "")
	}
	return out
}

func actionGlyphAndTone(actionID, mode string) (glyph, tone string) {
	low := strings.ToLower(actionID)
	switch {
	case strings.Contains(low, "create") || strings.Contains(low, "new") || strings.Contains(low, "add") || strings.Contains(low, "spawn"):
		return "+", "emerald"
	case strings.Contains(low, "edit") || strings.Contains(low, "set") || strings.Contains(low, "rename"):
		return "✎", "amber"
	case strings.Contains(low, "delete") || strings.Contains(low, "remove") || strings.Contains(low, "archive") || strings.Contains(low, "close") || strings.Contains(low, "cancel") || strings.Contains(low, "kill"):
		return "✕", "rose"
	case strings.Contains(low, "star"):
		return "★", "gold"
	case strings.Contains(low, "pin"):
		return "◈", "amber"
	case strings.Contains(low, "open") || strings.Contains(low, "show") || strings.Contains(low, "inspect") || strings.Contains(low, "attach"):
		return "▸", "cyan"
	case strings.Contains(low, "reply") || strings.Contains(low, "send") || strings.Contains(low, "prompt") || strings.Contains(low, "compose"):
		return "↩", "sky"
	case strings.Contains(low, "search") || strings.Contains(low, "filter") || strings.Contains(low, "find"):
		return "⌕", "teal"
	case strings.Contains(low, "refresh") || strings.Contains(low, "retry") || strings.Contains(low, "reload") || strings.Contains(low, "sync") || strings.Contains(low, "upgrade"):
		return "↻", "emerald"
	case strings.Contains(low, "undo"):
		return "↶", "violet"
	case strings.Contains(low, "help") || strings.Contains(low, "question") || strings.Contains(low, "ask"):
		return "?", "amber"
	case strings.Contains(low, "palette") || strings.Contains(low, "action") || strings.Contains(low, "menu"):
		return "⌘", "violet"
	case strings.Contains(low, "toggle") || strings.Contains(low, "complete") || strings.Contains(low, "done") || strings.Contains(low, "read"):
		return "✓", "emerald"
	case strings.Contains(low, "page."):
		return "▤", "teal"
	case strings.HasPrefix(mode, "minor."):
		return "◆", "amber"
	default:
		return "●", "cyan"
	}
}

func (a *App) resolveHoverInfo(items []actionbar.Item, meter *actionbar.ContextMeter) (hoveredID string, info actionbar.HoverInfo, menuHov, modeHov, ctxHov bool) {
	z, ok := a.mouse.hovered()
	if !ok {
		return "", actionbar.HoverInfo{}, false, false, false
	}
	switch z.Kind {
	case actionbar.HitKindMenu:
		return "", actionbar.HoverInfo{
			Glyph:       "···",
			Label:       "Actions Menu",
			Description: "Open all contextual actions for this screen and item",
			Tone:        "violet",
		}, true, false, false
	case actionbar.HitKindModeToggle:
		nextDesc := "Switch to expanded Action Buttons mode"
		if a.mouseMode() == actionbar.ModeButtons {
			nextDesc = "Switch to compact Action Dots + hover readout mode"
		}
		return "", actionbar.HoverInfo{
			Glyph:       "◈",
			Label:       "Mouse Mode",
			Description: nextDesc,
			Tone:        "cyan",
		}, false, true, false
	case actionbar.HitKindContext:
		desc := "Open agent pane"
		if u, paneTitle, found := a.contextUsageDetails(z.ID); found {
			modelPart := ""
			if u.Model != "" {
				modelPart = " · " + u.Model
			}
			desc = fmt.Sprintf("%s · %s/%s (%.0f%%)%s — click to open",
				cmp.Or(paneTitle, z.ID),
				transcript.FormatContextTokens(u.UsedTokens),
				transcript.FormatContextTokens(u.WindowTokens),
				u.Percent,
				modelPart,
			)
		} else if meter != nil {
			desc = fmt.Sprintf("%d%% context used (%s) — click to open pane", meter.Percent, meter.UsedText)
		}
		return "", actionbar.HoverInfo{
			Glyph:       "◔",
			Label:       "Agent Context",
			Description: desc,
			Tone:        actionbar.ContextMeterTone(meterPct(meter), a.ui.settingInt(domain.AgentContextWarnPctSetting, 60), a.ui.settingInt(domain.AgentContextCritPctSetting, 85)),
		}, false, false, true
	case actionbar.HitKindAction:
		for _, it := range items {
			if it.ID == z.ID {
				return it.ID, actionbar.HoverInfo{
					Glyph:       it.Glyph,
					Label:       it.Label,
					Description: it.Description,
					Key:         it.Key,
					Tone:        it.Tone,
				}, false, false, false
			}
		}
	case "tab":
		return "", actionbar.HoverInfo{
			Glyph:       "▤",
			Label:       domain.HumanName(strings.TrimPrefix(z.ID, "custom:")),
			Description: "Switch page tab",
			Tone:        "teal",
		}, false, false, false
	case "badge":
		return "", actionbar.HoverInfo{
			Glyph:       "◆",
			Label:       domain.HumanName(z.ID),
			Description: "Click badge to open",
			Tone:        "cyan",
		}, false, false, false
	}
	return "", actionbar.HoverInfo{}, false, false, false
}

func meterPct(m *actionbar.ContextMeter) int {
	if m == nil {
		return 0
	}
	return m.Percent
}

func (a *App) clickMouseActionBarHit(z render.HitZone) bool {
	switch z.Kind {
	case actionbar.HitKindMenu:
		a.openContextualActionsMenu(a.currentFacts())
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
	seen := map[string]bool{}
	var items []picker.Item

	addSpec := func(id, label, desc, key, group, tone string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		detail := desc
		if key != "" {
			if detail != "" {
				detail += " · [" + key + "]"
			} else {
				detail = "[" + key + "]"
			}
		}
		items = append(items, picker.Item{
			ID:     id,
			Label:  cmp.Or(label, domain.HumanName(id)),
			Badge:  cmp.Or(key, group),
			Detail: detail,
			Color:  tone,
			Group:  group,
		})
	}

	// 1. Contextual minor-mode bindings first (focused item & page actions).
	for _, b := range a.hintBindings(facts) {
		group := "Current Screen"
		tone := "cyan"
		if strings.HasPrefix(b.Mode, "minor.") {
			group = "Focused Item"
			tone = "amber"
		}
		var desc string
		if a.catalog != nil {
			if sp, ok := a.catalog.Get(b.Action); ok {
				desc = sp.Description
			}
		}
		addSpec(b.Action, a.bindingLabel(b), desc, b.Key, group, tone)
	}

	// 2. Full contextual actions list for this screen/overlay.
	for _, sp := range a.overlayActionsList(facts) {
		group := "Available Actions"
		if sp.Noun != "" {
			group = domain.HumanName(sp.Noun)
		}
		_, tone := actionGlyphAndTone(sp.ID, "")
		addSpec(sp.ID, cmp.Or(sp.Title, sp.ShortLabel, domain.HumanName(sp.Verb)), sp.Description, a.actionKey(sp.ID, sp.DefaultKey), group, tone)
	}

	// 3. Always include Mouse Mode switcher right at the bottom of ··· menu.
	if a.catalog != nil {
		for _, sp := range a.allActions() {
			if len(items) >= 120 {
				break
			}
			addSpec(sp.ID, cmp.Or(sp.Title, sp.ShortLabel, domain.HumanName(sp.Verb)), sp.Description, a.actionKey(sp.ID, sp.DefaultKey), "All Actions", "muted")
		}
	}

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

// Keep catalog import used cleanly even if helper changes.
var _ catalog.ActionSpec
