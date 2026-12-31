package app

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
)

type actionScopeHeader struct {
	scope    keymap.Scope
	title    string
	subtitle string
	cue      string
	tone     string
}

func (a *App) actionsShowScopes(curOverlay overlayKind) bool {
	return a.ui.settingBool("ui.actions_group_by_scope", true) &&
		(curOverlay == overlayActions || a.ui.settingBool("ui.palette_contextual", false))
}

func relatedScopeSubtitle(run []overlayActionItem) string {
	seen := make(map[string]bool, len(run))
	var nouns []string
	for _, e := range run {
		noun := strings.TrimSpace(e.spec.Noun)
		if noun == "" {
			noun = keymap.ActionPrefix(e.spec.ID)
		}
		if noun != "" && !seen[noun] {
			seen[noun] = true
			nouns = append(nouns, noun)
		}
	}
	if len(nouns) == 0 {
		return "parent records"
	}
	return strings.Join(nouns, " · ")
}

func actionScopeMeta(scope keymap.Scope, run []overlayActionItem, facts domain.Facts, recHdr recordScopeHeader) actionScopeHeader {
	switch scope {
	case keymap.ScopeNoun:
		return actionScopeHeader{
			scope:    scope,
			title:    cmp.Or(recHdr.line1, "Focused Record"),
			subtitle: recHdr.line2,
			cue:      "THIS RECORD",
			tone:     cmp.Or(recHdr.tone, "amber"),
		}
	case keymap.ScopeRelated:
		return actionScopeHeader{
			scope:    scope,
			title:    "Related",
			subtitle: relatedScopeSubtitle(run),
			cue:      "RELATED",
			tone:     "violet",
		}
	case keymap.ScopePage:
		return actionScopeHeader{
			scope:    scope,
			title:    cmp.Or(titleWords(facts.Page), "This Page"),
			subtitle: facts.Page,
			cue:      "THIS PAGE",
			tone:     "blue",
		}
	case keymap.ScopeGlobal:
		return actionScopeHeader{
			scope:    scope,
			title:    "Global",
			subtitle: "anywhere",
			cue:      "GLOBAL",
			tone:     "emerald",
		}
	default:
		return actionScopeHeader{
			scope:    scope,
			title:    "Other",
			subtitle: "catalog",
			cue:      "OTHER",
			tone:     "muted",
		}
	}
}

func (a *App) commandPickerItems(kind overlayKind, specsByID map[string]catalog.ActionSpec) []picker.Item {
	facts := a.currentFacts()
	entries := a.baseOverlayActionItems(kind, facts)
	isActions := kind == overlayActions
	showScopes := a.actionsShowScopes(kind)
	keysFirst := a.ui.settingBool("ui.command_keys_first", true)
	recHdr := a.focusedRecordScopeHeaderFor(kind, a.ui.currentPalette())

	scopeMetas := make(map[keymap.Scope]actionScopeHeader, 5)
	if showScopes {
		for i := 0; i < len(entries); {
			j := i + 1
			for j < len(entries) && entries[j].scope == entries[i].scope {
				j++
			}
			scopeMetas[entries[i].scope] = actionScopeMeta(entries[i].scope, entries[i:j], facts, recHdr)
			i = j
		}
	}

	items := make([]picker.Item, 0, len(entries))
	for _, e := range entries {
		sp := e.spec
		if specsByID != nil {
			specsByID[sp.ID] = sp
		}
		head := sp.ID
		if lbl := keymap.ScopeLabel(e.scope); lbl != "" && (isActions || showScopes) {
			head += " · " + lbl
		} else if sp.Mode != "" {
			head += " · " + sp.Mode
		}
		if e.key != "" {
			head += " · key " + e.key
		}
		body := sp.Title
		if sp.Description != "" {
			body += "\n" + sp.Description
		}
		it := picker.Item{
			ID:          sp.ID,
			Label:       sp.Title,
			SearchText:  actionHaystack(sp, e.key),
			PreviewHead: head,
			PreviewBody: body,
		}
		if showScopes {
			meta := scopeMetas[e.scope]
			it.Group = meta.title
			it.GroupSubtitle = meta.subtitle
			it.GroupRing = meta.cue
			it.GroupTone = meta.tone
			it.SubGroup = keymap.ActionPrefix(sp.ID)
			if keysFirst {
				it.KeyCap = e.key
				it.KeyCapTone = "amber"
				it.Detail = sp.ID
			} else {
				it.KeyCap = sp.ID
				it.KeyCapTone = "cyan"
				it.Badge = e.key
				it.Color = "amber"
			}
		} else if keysFirst {
			it.Badge = e.key
			it.Color = "amber"
			it.Detail = sp.ID
		} else {
			it.Badge = sp.ID
			it.Color = "cyan"
			it.Detail = e.key
		}
		items = append(items, it)
	}
	return items
}

func (a *App) openCommandModal(kind overlayKind) {
	isActions := kind == overlayActions
	title := "Command Palette — All Actions (:)"
	if isActions {
		title = "Contextual Actions — This Record · This Page · Global (;)"
		if !a.ui.settingBool("ui.actions_show_global", true) {
			title = "Contextual Actions — This Record · This Page (;)"
		}
		if dot, ok := a.dots.Focused(); ok {
			title = "Contextual Actions · " + dot.Label + " (;)"
		}
	}

	specsByID := make(map[string]catalog.ActionSpec, 128)
	buildItems := func() []picker.Item {
		return a.commandPickerItems(kind, specsByID)
	}
	items := buildItems()
	snap := newPageSnapshot(a)
	ask := picker.Ask{
		Title: title,
		Subline: func(it picker.Item) picker.Subline {
			if !a.ui.settingBool("ui.command_target", true) {
				return picker.Subline{}
			}
			sp, ok := specsByID[it.ID]
			if !ok {
				sp, ok = a.actionSpec(it.ID)
			}
			if !ok {
				return picker.Subline{}
			}
			return a.commandTargetSubline(sp)
		},
		FooterPrefix: page.FormatKeyHint(snap, " · ", page.KeyHint{Action: "picker.toggle_noun_view", Mode: "picker", Label: "by noun"}),
		Items:        items,
		Insert:       a.startsInFilter("picker."+string(kind), true, len(items)),
		Reload:       buildItems,
		PickerID:     "picker." + string(kind),
		StartMode:    a.pickerConfig("picker." + string(kind)).StartMode(),
		Grouped:      true,
	}
	a.openDialog(kind, picker.Spec(ask), func(answer any) {
		switch answer := answer.(type) {
		case picker.Closed:
			a.closeModal()
		case picker.Picked:
			chosen, ok := specsByID[answer.Item.ID]
			if !ok {
				chosen, ok = a.actionSpec(answer.Item.ID)
			}
			if !ok {
				return
			}
			useDot := isActions && a.dots.HasFocus()
			fromPage := a.ui.currentPage()
			a.closeModal()
			nextOverlay := a.ui.currentOverlay()
			if strings.HasPrefix(chosen.ID, "ui.page.") || strings.HasPrefix(chosen.ID, "ui.nav.") || chosen.ID == "ui.tasks.modal" || chosen.ID == "ui.today.modal" || chosen.ID == "checklist.new_modal" {
				a.ui.clearOverlay()
				nextOverlay = overlayNone
			}
			defer a.ui.leaveModalOnPageChange(nextOverlay, fromPage)
			if useDot {
				target, ok := a.dotActionTarget()
				if !ok {
					a.ui.setStatus("Dot target no longer exists", true)
					return
				}
				a.paletteActionForTarget(chosen, target, true)
			} else {
				a.paletteAction(chosen)
			}
		}
	})
}
