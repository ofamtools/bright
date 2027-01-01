package app

import (
	"cmp"
	"context"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/app/mousebar"
	"ofam.dev/mabuchii/internal/app/pickergroup"
	"ofam.dev/mabuchii/internal/catalog"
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

	items := a.buildContextMenuItems(facts, targetLabel, targetBadge, targetTone)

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

// buildContextMenuItems mirrors Contextual Actions & Contextual Help by ordering and
// grouping actions strictly along the active ContextChain:
// THIS RECORD (ScopeNoun) -> RELATED (ScopeRelated) -> THIS PAGE (ScopePage) -> GLOBAL (ScopeGlobal).
func (a *App) buildContextMenuItems(facts domain.Facts, targetLabel, targetBadge, targetTone string) []contextmenu.Item {
	const maxItems = 60
	placed := a.baseOverlayActionItems(overlayActions, facts)

	// Collect related specs upfront so ActionScopeMeta can build the related-nouns subtitle.
	var relatedSpecs []catalog.ActionSpec
	for _, it := range placed {
		if it.scope == keymap.ScopeRelated {
			relatedSpecs = append(relatedSpecs, it.spec)
		}
	}

	scopeHeader := func(sc keymap.Scope) pickergroup.ScopeHeader {
		return pickergroup.ActionScopeMeta(sc, relatedSpecs, facts.Page, targetLabel, targetBadge, targetTone)
	}

	seen := make(map[string]bool, min(len(placed), maxItems))
	out := make([]contextmenu.Item, 0, min(len(placed), maxItems))

	for _, it := range placed {
		if it.spec.ID == "" || seen[it.spec.ID] || len(out) >= maxItems {
			continue
		}
		seen[it.spec.ID] = true
		hdr := scopeHeader(it.scope)
		label := cmp.Or(strings.TrimSpace(it.spec.ShortLabel), strings.TrimSpace(it.spec.Title), domain.HumanName(it.spec.Verb), domain.HumanName(it.spec.ID))
		mode := ""
		if it.scope == keymap.ScopeNoun || it.scope == keymap.ScopeRelated {
			mode = "minor." + it.spec.Noun
		}
		glyph, tone := mousebar.ActionGlyphAndTone(it.spec.ID, mode)
		out = append(out, contextmenu.Item{
			ID:          it.spec.ID,
			Label:       label,
			Description: cmp.Or(strings.TrimSpace(it.spec.Description), label),
			Glyph:       glyph,
			Key:         it.key,
			Group:       hdr.Title,
			GroupCue:    hdr.Cue,
			GroupTone:   hdr.Tone,
			Tone:        tone,
			Destructive: it.spec.Destructive,
		})
	}

	// Fallback if dispatcher returned no scoped specs (e.g. minimal unit test harness):
	// populate from live contextual keymap bindings grouped by BindingScope.
	if len(out) == 0 {
		for _, b := range a.hintBindings(facts) {
			if b.Action == "" || seen[b.Action] || len(out) >= maxItems {
				continue
			}
			seen[b.Action] = true
			sc := keymap.BindingScope(b)
			hdr := scopeHeader(sc)
			label := a.bindingLabel(b)
			var desc string
			var destructive bool
			if a.catalog != nil {
				if sp, ok := a.catalog.Get(b.Action); ok {
					if label == "" {
						label = cmp.Or(sp.ShortLabel, sp.Title, domain.HumanName(sp.Verb))
					}
					desc = sp.Description
					destructive = sp.Destructive
				}
			}
			label = cmp.Or(strings.TrimSpace(label), domain.HumanName(b.Action))
			glyph, tone := mousebar.ActionGlyphAndTone(b.Action, b.Mode)
			out = append(out, contextmenu.Item{
				ID:          b.Action,
				Label:       label,
				Description: cmp.Or(strings.TrimSpace(desc), label),
				Glyph:       glyph,
				Key:         b.Key,
				Group:       hdr.Title,
				GroupCue:    hdr.Cue,
				GroupTone:   hdr.Tone,
				Tone:        tone,
				Destructive: destructive,
			})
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

// handleContextMenuHover updates hovered tile state and reports whether the hovered item changed.
func (a *App) handleContextMenuHover(x, y int) (open bool, changed bool) {
	m := appContextMenus.get(a)
	if m == nil {
		return false, false
	}
	for _, z := range a.screen.HitsAt(x, y) {
		if z.Scope == "ctxmenu" && z.Kind == contextmenu.HitKindItem {
			return true, m.SetHovered(z.Index)
		}
	}
	return true, m.SetHovered(-1)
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
