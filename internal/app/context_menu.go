package app

import (
	"cmp"
	"context"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/app/mousebar"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/contextmenu"
	"ofam.dev/o-tui/screen"
)

// contextMenuTable binds each App to its active right-click-style contextmenu.Menu without
// adding fields to App or uiState. Strictly encapsulated: zero exported fields.
type contextMenuTable struct {
	mu    sync.Mutex
	byApp map[*App]*contextmenu.Menu
}

var appContextMenus = &contextMenuTable{byApp: make(map[*App]*contextmenu.Menu)}

func (t *contextMenuTable) get(a *App) *contextmenu.Menu {
	t.mu.Lock()
	m := t.byApp[a]
	t.mu.Unlock()
	return m
}

func (t *contextMenuTable) set(a *App, m *contextmenu.Menu) {
	t.mu.Lock()
	if m == nil {
		delete(t.byApp, a)
	} else {
		t.byApp[a] = m
	}
	t.mu.Unlock()
}

func (a *App) contextMenuOpen() bool {
	return appContextMenus.get(a) != nil
}

func (a *App) closeContextMenu() {
	appContextMenus.set(a, nil)
}

func (a *App) openRowContextMenu(anchorX, anchorY int) {
	facts := a.currentFacts()
	items := a.buildContextMenuItems(facts)

	title := "Actions"
	targetLabel := ""
	targetBadge := ""
	targetTone := "violet"
	if facts.FocusedKind != "" {
		targetBadge = domain.HumanName(facts.FocusedKind)
		targetTone = cmp.Or(a.ui.nounColorName(facts.FocusedKind), "violet")
		title = targetBadge + " Actions"
		if facts.FocusedID != "" {
			if rec, ok := a.recordFor(domain.Ref{Kind: facts.FocusedKind, ID: facts.FocusedID}); ok {
				targetLabel = cmp.Or(rec.Title(), rec.ID)
			} else {
				targetLabel = facts.FocusedID
			}
		}
	} else if facts.Page != "" {
		targetBadge = domain.HumanName(facts.Page)
		title = targetBadge + " Actions"
	}

	style := contextmenu.ParseStyleMode(a.ui.settingValue(domain.ContextMenuStyleSetting, string(contextmenu.ModeTiles)))
	cols := a.ui.settingInt(domain.ContextMenuColsSetting, 6)
	tileW := a.ui.settingInt(domain.ContextMenuTileWidthSetting, 2)
	side := contextmenu.ParseInspectorSide(a.ui.settingValue(domain.ContextMenuInspectorSideSetting, string(contextmenu.InspectorRight)))

	m := contextmenu.New(contextmenu.Config{
		Title:         title,
		TargetLabel:   targetLabel,
		TargetBadge:   targetBadge,
		TargetTone:    targetTone,
		Mode:          style,
		TileCols:      cols,
		ButtonCols:    2,
		TileWidth:     tileW,
		InspectorSide: side,
		AnchorX:       anchorX,
		AnchorY:       anchorY,
		Items:         items,
	})
	appContextMenus.set(a, m)
}

func (a *App) buildContextMenuItems(facts domain.Facts) []contextmenu.Item {
	const maxItems = 48
	seen := make(map[string]bool, maxItems)
	var out []contextmenu.Item

	add := func(id, label, desc, key, group, mode string, destructive bool) {
		if id == "" || seen[id] || len(out) >= maxItems {
			return
		}
		if a.catalog != nil {
			if sp, ok := a.catalog.Get(id); ok {
				if label == "" {
					label = cmp.Or(sp.ShortLabel, sp.Title, domain.HumanName(sp.Verb))
				}
				if desc == "" {
					desc = sp.Description
				}
				if !destructive {
					destructive = sp.Destructive
				}
			}
		}
		label = cmp.Or(strings.TrimSpace(label), domain.HumanName(id))
		glyph, tone := mousebar.ActionGlyphAndTone(id, mode)
		seen[id] = true
		out = append(out, contextmenu.Item{
			ID:          id,
			Label:       label,
			Description: cmp.Or(strings.TrimSpace(desc), label),
			Glyph:       glyph,
			Key:         key,
			Group:       group,
			Tone:        tone,
			Destructive: destructive,
		})
	}

	// 1. Focused-item minor-mode actions first (highest relevance to the row whose ··· was clicked).
	bindings := a.hintBindings(facts)
	for _, b := range bindings {
		if strings.HasPrefix(b.Mode, "minor.") {
			add(b.Action, a.bindingLabel(b), "", b.Key, "Focused Item", b.Mode, false)
		}
	}
	// 2. Contextual overlay actions for this screen/record.
	for _, sp := range a.overlayActionsList(facts) {
		if len(out) >= maxItems {
			break
		}
		grp := "Available"
		if sp.Noun != "" {
			grp = domain.HumanName(sp.Noun)
		}
		add(sp.ID, cmp.Or(sp.ShortLabel, sp.Title), sp.Description, a.actionKey(sp.ID, sp.DefaultKey), grp, "", sp.Destructive)
	}
	// 3. Remaining global/screen bindings so the 6-column matrix is richly populated.
	for _, b := range bindings {
		if !strings.HasPrefix(b.Mode, "minor.") {
			add(b.Action, a.bindingLabel(b), "", b.Key, "Screen", b.Mode, false)
		}
	}
	return out
}

func (a *App) drawContextMenu(sw, sh int, pal render.Palette) {
	m := appContextMenus.get(a)
	if m == nil || sw < 24 || sh < 10 {
		return
	}
	bounds := screen.Rect{X: 0, Y: 1, W: sw, H: max(8, sh-2)}
	contextmenu.Draw(a.screen.Core(), bounds, m, "ctxmenu", pal)
}

func (a *App) handleContextMenuHover(x, y int) bool {
	m := appContextMenus.get(a)
	if m == nil {
		return false
	}
	for _, z := range a.screen.HitsAt(x, y) {
		if z.Scope == "ctxmenu" && z.Kind == contextmenu.HitKindItem {
			m.SetHovered(z.Index)
			return true
		}
	}
	m.SetHovered(-1)
	return true
}

func (a *App) handleContextMenuClick(x, y int) bool {
	m := appContextMenus.get(a)
	if m == nil {
		return false
	}
	hits := a.screen.HitsAt(x, y)
	for _, z := range hits {
		if z.Scope != "ctxmenu" {
			continue
		}
		switch z.Kind {
		case contextmenu.HitKindClose:
			a.closeContextMenu()
			return true
		case contextmenu.HitKindMode:
			next := m.ToggleMode()
			if a.store != nil {
				_, _ = a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.ContextMenuStyleSetting}, "value", string(next))
				a.reloadCache()
			}
			return true
		case contextmenu.HitKindItem:
			actionID := z.ID
			a.closeContextMenu()
			if actionID != "" {
				a.executeBoundAction(actionID, nil)
			}
			return true
		}
	}
	// Click inside popover frame (e.g. Inspector) keeps it open; click outside dismisses it.
	if !m.Rect().Contains(x, y) {
		a.closeContextMenu()
	}
	return true
}

func (a *App) handleContextMenuWheel(delta int) bool {
	m := appContextMenus.get(a)
	if m == nil {
		return false
	}
	if delta > 0 {
		m.Scroll(1)
	} else if delta < 0 {
		m.Scroll(-1)
	}
	return true
}

func (a *App) handleContextMenuKey(k keymap.Key) bool {
	m := appContextMenus.get(a)
	if m == nil {
		return false
	}
	switch k.Name {
	case "esc", "q":
		a.closeContextMenu()
	case "tab":
		next := m.ToggleMode()
		if a.store != nil {
			_, _ = a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.ContextMenuStyleSetting}, "value", string(next))
			a.reloadCache()
		}
	case "h", "left":
		m.Move(-1, 0)
	case "l", "right":
		m.Move(1, 0)
	case "k", "up":
		m.Move(0, -1)
	case "j", "down":
		m.Move(0, 1)
	case "enter", " ":
		it, _, ok := m.ActiveItem()
		a.closeContextMenu()
		if ok && it.ID != "" {
			a.executeBoundAction(it.ID, nil)
		}
	}
	return true
}
