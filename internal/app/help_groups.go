package app

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/app/pickergroup"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
)

type helpModeRing = pickergroup.HelpRing

type helpModeGroupKey struct {
	ring helpModeRing
	mode string
}

func classifyHelpBinding(b keymap.Binding, baseFacts domain.Facts, other bool) (helpModeRing, string, keymap.Scope) {
	return pickergroup.ClassifyHelpBinding(b, baseFacts, other)
}

func (a *App) modePriorities() map[string]int {
	modes := a.ui.listOf("mode")
	out := make(map[string]int, len(modes))
	for _, m := range modes {
		out[m.ID] = m.IntProp("priority")
	}
	return out
}

func groupHelpEntriesByMode(items []helpBindingItem, activeMinors []string, priorities map[string]int) []helpBindingItem {
	return pickergroup.GroupHelpByMode(items, activeMinors, priorities,
		func(it helpBindingItem) (helpModeRing, string) { return it.ring, it.mode },
		func(it helpBindingItem) keymap.Binding { return it.binding },
	)
}

func (a *App) helpModeTitle(modeID string) string {
	for _, m := range a.ui.listOf("mode") {
		if m.ID == modeID {
			if title := strings.TrimSpace(m.StringProp("title")); title != "" {
				return title
			}
		}
	}
	return pickergroup.FormatHelpModeTitle(modeID)
}

func (a *App) helpContextSubtitle(facts domain.Facts) string {
	recLbl := "none"
	if rec, ok := a.focusedRecord(); ok {
		recLbl = rec.Kind
		if title := rec.Title(); title != rec.ID {
			recLbl += " · " + render.Truncate(title, 24)
		}
	}
	return fmt.Sprintf("Page: %s/%s · Record: %s · Major: %s · Minor: %s",
		facts.Page, a.focusSection(facts, false), recLbl, facts.MajorMode, cmp.Or(strings.Join(facts.MinorModes, ", "), "none"))
}

func (a *App) helpPickerItems() []picker.Item {
	facts := a.currentFacts()
	facts.MajorMode = a.ui.currentMajorMode()
	entries := a.helpEntries(facts)
	groupByMode := a.ui.settingBool(domain.HelpGroupByModeSetting, true)
	recHdr := a.focusedRecordScopeHeaderFor(overlayHelp, a.ui.currentPalette())

	var firstNounKey helpModeGroupKey
	hasFirstNoun := false
	if groupByMode && recHdr.line1 != "" {
		for _, e := range entries {
			if e.scope == keymap.ScopeNoun {
				firstNounKey = helpModeGroupKey{ring: e.ring, mode: e.mode}
				hasFirstNoun = true
				break
			}
		}
	}

	items := make([]picker.Item, 0, len(entries))
	for i, e := range entries {
		b := e.binding
		lbl := a.bindingLabel(b)
		desc := lbl
		if sp, ok := a.catalog.Get(b.Action); ok && sp.Description != "" {
			desc = sp.Title + " — " + sp.Description
		}
		scopeLabel := keymap.ScopeLabel(e.scope)
		previewHead := fmt.Sprintf("%s  ·  %s  ·  %s  ·  [%s]", b.Key, b.Action, scopeLabel, b.Mode)
		searchText := b.Key + " " + b.Action + " " + b.Mode + " " + lbl + " " + desc + " " + scopeLabel
		id := fmt.Sprintf("%d:%s|%s|%s", i, b.Mode, b.Key, b.Action)

		it := picker.Item{
			ID:          id,
			SearchText:  searchText,
			PreviewHead: previewHead,
			PreviewBody: desc,
		}
		if groupByMode {
			cue, tone := pickergroup.HelpRingStyle(e.ring)
			sub := e.mode
			if hasFirstNoun && e.ring == firstNounKey.ring && e.mode == firstNounKey.mode {
				if sub != "" {
					sub += " · " + recHdr.line1
				} else {
					sub = recHdr.line1
				}
				if recHdr.tone != "" {
					tone = recHdr.tone
				}
			}
			it.KeyCap = b.Key
			it.KeyCapTone = "amber"
			it.Label = b.Action
			it.Detail = lbl
			it.Group = a.helpModeTitle(e.mode)
			it.GroupSubtitle = sub
			it.GroupRing = cue
			it.GroupTone = tone
		} else {
			it.Badge = strings.ToUpper(scopeLabel)
			it.Color = pickergroup.HelpCoarseScopeTone(e.scope)
			it.Label = fmt.Sprintf("%-9s %s", b.Key, b.Action)
			it.Detail = fmt.Sprintf("[%s] %s", b.Mode, lbl)
		}
		items = append(items, it)
	}
	return items
}

func (a *App) openHelpModal() {
	facts := a.currentFacts()
	facts.MajorMode = a.ui.currentMajorMode()
	snap := newPageSnapshot(a)
	title := "Contextual Help — This Record · This Page · Global (?)"
	if mk := cmp.Or(page.KeyForMode(snap, "history.mark", "global"), page.KeyForMode(snap, "history.mark", "normal")); mk != "" {
		title += " · " + mk + " mark"
	}
	items := a.helpPickerItems()
	ask := picker.Ask{
		Title:        title,
		Subtitle:     a.helpContextSubtitle(facts),
		SubtitleTone: "emerald",
		FooterPrefix: page.FormatKeyHint(snap, " · ", page.KeyHint{Action: "picker.toggle_noun_view", Mode: "picker", Label: "by noun"}),
		Items:        items,
		Insert:       a.startsInFilter("picker.help", false, len(items)),
		KeepOpen:     true,
		Reload:       a.helpPickerItems,
		PickerID:     "picker.help",
		StartMode:    a.pickerConfig("picker.help").StartMode(),
		Grouped:      true,
	}
	a.openDialog(overlayHelp, picker.Spec(ask), func(answer any) {
		if _, closed := answer.(picker.Closed); closed {
			a.closeModal()
		}
	})
}
