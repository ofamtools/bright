package app

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
)

// helpModeRing orders mode groups in exact ContextChain precedence order:
// focused live/dot -> active noun minor modes -> sub-page minor modes ->
// page minor mode -> trait minor modes -> active major mode -> global -> other major modes.
type helpModeRing uint8

const (
	helpRingFocused helpModeRing = iota
	helpRingNoun
	helpRingSubPage
	helpRingPage
	helpRingTrait
	helpRingMajor
	helpRingGlobal
	helpRingOther
)

type helpModeGroupKey struct {
	ring helpModeRing
	mode string
}

type helpModeGroup struct {
	key  helpModeGroupKey
	rows []helpBindingItem
}

func classifyHelpBinding(b keymap.Binding, baseFacts domain.Facts, other bool) (helpModeRing, string, keymap.Scope) {
	major := cmp.Or(strings.TrimSpace(baseFacts.MajorMode), "normal")
	mode := strings.TrimSpace(b.Mode)
	if mode == "" {
		mode = major
	}
	if other {
		return helpRingOther, mode, keymap.ScopeOther
	}
	sc := keymap.BindingScope(b)
	switch {
	case mode == "minor.pane.live":
		return helpRingFocused, mode, keymap.ScopeNoun
	case keymap.IsSubPageMinorMode(mode):
		return helpRingSubPage, mode, keymap.ScopePage
	case keymap.IsPageMinorMode(mode):
		return helpRingPage, mode, keymap.ScopePage
	case keymap.IsTraitMinorMode(mode):
		return helpRingTrait, mode, keymap.ScopePage
	case strings.HasPrefix(mode, "minor."):
		return helpRingNoun, mode, keymap.ScopeNoun
	case sc == keymap.ScopeNoun:
		return helpRingFocused, "dot", keymap.ScopeNoun
	case sc == keymap.ScopePage:
		if baseFacts.Page != "" {
			return helpRingPage, "minor.page." + baseFacts.Page, keymap.ScopePage
		}
		return helpRingPage, mode, keymap.ScopePage
	case mode == "global":
		return helpRingGlobal, "global", keymap.ScopeGlobal
	case mode == major:
		return helpRingMajor, mode, keymap.ScopeGlobal
	default:
		return helpRingOther, mode, keymap.ScopeOther
	}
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
	minorRank := make(map[string]int, len(activeMinors))
	for i, m := range activeMinors {
		if _, ok := minorRank[m]; !ok {
			minorRank[m] = i
		}
	}

	byKey := make(map[helpModeGroupKey]int)
	var groups []helpModeGroup
	for _, it := range items {
		k := helpModeGroupKey{ring: it.ring, mode: it.mode}
		idx, ok := byKey[k]
		if !ok {
			idx = len(groups)
			byKey[k] = idx
			groups = append(groups, helpModeGroup{key: k})
		}
		groups[idx].rows = append(groups[idx].rows, it)
	}

	sort.SliceStable(groups, func(i, j int) bool {
		gi, gj := groups[i].key, groups[j].key
		if gi.ring != gj.ring {
			return gi.ring < gj.ring
		}
		ri, oki := minorRank[gi.mode]
		rj, okj := minorRank[gj.mode]
		if oki != okj {
			return oki
		}
		if oki && ri != rj {
			return ri < rj
		}
		if pi, pj := priorities[gi.mode], priorities[gj.mode]; pi != pj {
			return pi > pj
		}
		return gi.mode < gj.mode
	})

	out := make([]helpBindingItem, 0, len(items))
	for i := range groups {
		sortHelpGroup(groups[i].rows, false)
		out = append(out, groups[i].rows...)
	}
	return out
}

func (a *App) helpModeTitle(modeID string) string {
	for _, m := range a.ui.listOf("mode") {
		if m.ID == modeID {
			if title := strings.TrimSpace(m.StringProp("title")); title != "" {
				return title
			}
		}
	}
	return formatHelpModeTitle(modeID)
}

func formatHelpModeTitle(modeID string) string {
	switch modeID {
	case "", "normal":
		return "Normal Mode"
	case "global":
		return "Global"
	case "insert":
		return "Insert Mode"
	case "picker":
		return "Picker Mode"
	case "terminal":
		return "Terminal Mode"
	case "search":
		return "Search Mode"
	case "dot":
		return "Focused Dot"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor.trait."); ok {
		return titleWords(rest) + " Trait Mode"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor.page."); ok {
		if pg, reg, hasSub := strings.Cut(rest, "."); hasSub {
			return titleWords(pg) + " " + titleWords(reg) + " Mode"
		}
		return titleWords(rest) + " Page Mode"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor."); ok {
		return titleWords(rest) + " Mode"
	}
	return titleWords(modeID) + " Mode"
}

func titleWords(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || unicode.IsSpace(r)
	})
	for i, p := range parts {
		if p == "" {
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func helpRingStyle(ring helpModeRing) (cue, tone string) {
	switch ring {
	case helpRingFocused:
		return "THIS RECORD", "amber"
	case helpRingNoun:
		return "THIS RECORD", "cyan"
	case helpRingSubPage:
		return "SUB-PAGE", "violet"
	case helpRingPage:
		return "THIS PAGE", "blue"
	case helpRingTrait:
		return "TRAIT", "emerald"
	case helpRingMajor:
		return "MAJOR", "cyan"
	case helpRingGlobal:
		return "GLOBAL", "blue"
	default:
		return "OTHER", "muted"
	}
}

func helpCoarseScopeTone(scope keymap.Scope) string {
	switch scope {
	case keymap.ScopeNoun:
		return "amber"
	case keymap.ScopePage:
		return "blue"
	case keymap.ScopeGlobal:
		return "emerald"
	default:
		return "muted"
	}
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
			cue, tone := helpRingStyle(e.ring)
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
			it.Color = helpCoarseScopeTone(e.scope)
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
	if mk := page.KeyForMode(snap, "history.mark", "global"); mk != "" {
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
