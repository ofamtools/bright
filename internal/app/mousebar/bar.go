package mousebar

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/app/contextusage"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-agentkit/transcript"
	"ofam.dev/o-tui/actionbar"
	"ofam.dev/o-tui/screen"
)

// Style builds the actionbar.Style for the bottom mouse bar.
func Style(mode actionbar.Mode, pal render.Palette, menuHov, modeHov bool, maxDots, maxBtns int) actionbar.Style {
	toggleLabel := "● Dots"
	if mode == actionbar.ModeButtons {
		toggleLabel = "▤ Btns"
	}
	return actionbar.Style{
		Scope:             "shell",
		RowBG:             pal.Surface,
		MenuLabel:         "···",
		MenuHit:           screen.HitZone{Scope: "shell", Kind: actionbar.HitKindMenu, ID: "menu"},
		MenuHovered:       menuHov,
		ModeToggleLabel:   toggleLabel,
		ModeToggleHit:     screen.HitZone{Scope: "shell", Kind: actionbar.HitKindModeToggle, ID: string(mode)},
		ModeToggleHovered: modeHov,
		IdleHoverPrompt:   "Hover a dot or click ··· for contextual actions",
		MaxDots:           maxDots,
		MaxButtons:        maxBtns,
	}
}

// BuildItems turns active contextual keymap bindings into compact actionbar items
// without performing any database queries or allocating auxiliary maps.
func BuildItems(
	bindings []keymap.Binding,
	maxItems int,
	cat *catalog.Catalog,
	bindingLabel func(keymap.Binding) string,
) []actionbar.Item {
	if maxItems <= 0 || len(bindings) == 0 {
		return nil
	}
	capHint := min(len(bindings), maxItems)
	out := make([]actionbar.Item, 0, capHint)

	addAction := func(b keymap.Binding) {
		if b.Action == "" || len(out) >= maxItems {
			return
		}
		for i := range out {
			if out[i].ID == b.Action {
				return
			}
		}
		label := bindingLabel(b)
		var desc string
		if cat != nil {
			if sp, ok := cat.Get(b.Action); ok {
				if label == "" {
					label = cmp.Or(sp.ShortLabel, sp.Title, domain.HumanName(sp.Verb))
				}
				desc = sp.Description
			}
		}
		label = cmp.Or(strings.TrimSpace(label), domain.HumanName(b.Action))
		if desc == "" {
			desc = label
		}
		glyph, tone := ActionGlyphAndTone(b.Action, b.Mode)
		out = append(out, actionbar.Item{
			ID:          b.Action,
			Label:       label,
			Description: desc,
			Key:         b.Key,
			Glyph:       glyph,
			Tone:        tone,
			Hit: screen.HitZone{
				Scope: "shell",
				Kind:  actionbar.HitKindAction,
				ID:    b.Action,
				Index: len(out),
			},
		})
	}

	// 1. Prioritize active minor-mode bindings (focused record & current page actions).
	for _, b := range bindings {
		if strings.HasPrefix(b.Mode, "minor.") {
			addAction(b)
			if len(out) >= maxItems {
				return out
			}
		}
	}
	// 2. Remaining contextual keymap bindings for this moment.
	for _, b := range bindings {
		if !strings.HasPrefix(b.Mode, "minor.") {
			addAction(b)
			if len(out) >= maxItems {
				return out
			}
		}
	}
	return out
}

// ActionGlyphAndTone picks a semantic glyph and palette tone name for an action ID.
func ActionGlyphAndTone(actionID, mode string) (glyph, tone string) {
	low := actionID
	for i := 0; i < len(actionID); i++ {
		if actionID[i] >= 'A' && actionID[i] <= 'Z' {
			low = strings.ToLower(actionID)
			break
		}
	}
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

// ResolveHover turns the current hovered hit zone into actionbar hover-readout metadata.
func ResolveHover(
	z render.HitZone,
	hasHover bool,
	mode actionbar.Mode,
	items []actionbar.Item,
	meter *actionbar.ContextMeter,
	ctxDetails func(paneID string) (transcript.ContextUsage, string, bool),
	warnPct, critPct int,
) (hoveredID string, info actionbar.HoverInfo, menuHov, modeHov, ctxHov bool) {
	if !hasHover {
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
		if mode == actionbar.ModeButtons {
			nextDesc = "Switch to compact Action Dots + hover readout mode"
		}
		return "", actionbar.HoverInfo{
			Glyph:       "◈",
			Label:       "Mouse Mode",
			Description: nextDesc,
			Tone:        "cyan",
		}, false, true, false
	case actionbar.HitKindContext:
		var u transcript.ContextUsage
		var paneTitle string
		var found bool
		if ctxDetails != nil {
			u, paneTitle, found = ctxDetails(z.ID)
		}
		pct := 0
		if meter != nil {
			pct = meter.Percent
		}
		return "", actionbar.HoverInfo{
			Glyph:       "◔",
			Label:       "Agent Context",
			Description: contextusage.HoverDescription(z.ID, paneTitle, u, found, meter),
			Tone:        actionbar.ContextMeterTone(pct, warnPct, critPct),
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

// BuildMenuPickerItems builds the grouped contextual picker list for the ··· Actions Menu.
func BuildMenuPickerItems(
	bindings []keymap.Binding,
	overlaySpecs, allSpecs []catalog.ActionSpec,
	cat *catalog.Catalog,
	bindingLabel func(keymap.Binding) string,
	actionKey func(id, def string) string,
) []picker.Item {
	seen := make(map[string]bool, len(bindings)+len(overlaySpecs))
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

	for _, b := range bindings {
		group := "Current Screen"
		tone := "cyan"
		if strings.HasPrefix(b.Mode, "minor.") {
			group = "Focused Item"
			tone = "amber"
		}
		var desc string
		if cat != nil {
			if sp, ok := cat.Get(b.Action); ok {
				desc = sp.Description
			}
		}
		addSpec(b.Action, bindingLabel(b), desc, b.Key, group, tone)
	}
	for _, sp := range overlaySpecs {
		group := "Available Actions"
		if sp.Noun != "" {
			group = domain.HumanName(sp.Noun)
		}
		_, tone := ActionGlyphAndTone(sp.ID, "")
		addSpec(sp.ID, cmp.Or(sp.Title, sp.ShortLabel, domain.HumanName(sp.Verb)), sp.Description, actionKey(sp.ID, sp.DefaultKey), group, tone)
	}
	for _, sp := range allSpecs {
		if len(items) >= 120 {
			break
		}
		addSpec(sp.ID, cmp.Or(sp.Title, sp.ShortLabel, domain.HumanName(sp.Verb)), sp.Description, actionKey(sp.ID, sp.DefaultKey), "All Actions", "muted")
	}
	return items
}
