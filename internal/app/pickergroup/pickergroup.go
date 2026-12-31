// Package pickergroup provides pure grouping, classification, and header formatting
// helpers for grouped picker modals (Help, Contextual Actions, Palette, and Settings).
package pickergroup

import (
	"cmp"
	"sort"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/settings"
)

// HelpRing orders mode groups in exact ContextChain precedence order:
// focused live/dot -> active noun minor modes -> sub-page minor modes ->
// page minor mode -> trait minor modes -> active major mode -> global -> other major modes.
type HelpRing uint8

const (
	HelpRingFocused HelpRing = iota
	HelpRingNoun
	HelpRingSubPage
	HelpRingPage
	HelpRingTrait
	HelpRingMajor
	HelpRingGlobal
	HelpRingOther
)

// ScopeHeader describes a rendered picker group header.
type ScopeHeader struct {
	Scope    keymap.Scope
	Title    string
	Subtitle string
	Cue      string
	Tone     string
}

// ClassifyHelpBinding maps a keybinding into its ContextChain ring, mode label, and coarse scope.
func ClassifyHelpBinding(b keymap.Binding, baseFacts domain.Facts, other bool) (HelpRing, string, keymap.Scope) {
	major := cmp.Or(strings.TrimSpace(baseFacts.MajorMode), "normal")
	mode := strings.TrimSpace(b.Mode)
	if mode == "" {
		mode = major
	}
	if other {
		return HelpRingOther, mode, keymap.ScopeOther
	}
	sc := keymap.BindingScope(b)
	switch {
	case mode == "minor.pane.live":
		return HelpRingFocused, mode, keymap.ScopeNoun
	case keymap.IsSubPageMinorMode(mode):
		return HelpRingSubPage, mode, keymap.ScopePage
	case keymap.IsPageMinorMode(mode):
		return HelpRingPage, mode, keymap.ScopePage
	case keymap.IsTraitMinorMode(mode):
		return HelpRingTrait, mode, keymap.ScopePage
	case strings.HasPrefix(mode, "minor."):
		return HelpRingNoun, mode, keymap.ScopeNoun
	case sc == keymap.ScopeNoun:
		return HelpRingFocused, "dot", keymap.ScopeNoun
	case sc == keymap.ScopePage:
		if baseFacts.Page != "" {
			return HelpRingPage, "minor.page." + baseFacts.Page, keymap.ScopePage
		}
		return HelpRingPage, mode, keymap.ScopePage
	case mode == "global":
		return HelpRingGlobal, "global", keymap.ScopeGlobal
	case mode == major:
		return HelpRingMajor, mode, keymap.ScopeGlobal
	default:
		return HelpRingOther, mode, keymap.ScopeOther
	}
}

// SortHelpRows sorts help rows stably by action prefix, non-motion before motion, action ID, and key.
func SortHelpRows[T any](rows []T, bindingOf func(T) keymap.Binding, byMode bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		bi, bj := bindingOf(rows[i]), bindingOf(rows[j])
		if byMode && bi.Mode != bj.Mode {
			return bi.Mode < bj.Mode
		}
		pi, pj := keymap.ActionPrefix(bi.Action), keymap.ActionPrefix(bj.Action)
		if pi != pj {
			return pi < pj
		}
		mi, mj := bi.Action == "ui.motion", bj.Action == "ui.motion"
		if mi != mj {
			return !mi
		}
		if bi.Action != bj.Action {
			return bi.Action < bj.Action
		}
		return bi.Key < bj.Key
	})
}

// GroupHelpByMode partitions and orders help entries by (ring, mode) in ContextChain precedence order.
func GroupHelpByMode[T any](
	items []T,
	activeMinors []string,
	priorities map[string]int,
	keyOf func(T) (HelpRing, string),
	bindingOf func(T) keymap.Binding,
) []T {
	type groupKey struct {
		ring HelpRing
		mode string
	}
	type group struct {
		key  groupKey
		rows []T
	}
	minorRank := make(map[string]int, len(activeMinors))
	for i, m := range activeMinors {
		if _, ok := minorRank[m]; !ok {
			minorRank[m] = i
		}
	}

	byKey := make(map[groupKey]int)
	var groups []group
	for _, it := range items {
		r, m := keyOf(it)
		k := groupKey{ring: r, mode: m}
		idx, ok := byKey[k]
		if !ok {
			idx = len(groups)
			byKey[k] = idx
			groups = append(groups, group{key: k})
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

	out := make([]T, 0, len(items))
	for i := range groups {
		SortHelpRows(groups[i].rows, bindingOf, false)
		out = append(out, groups[i].rows...)
	}
	return out
}

// FormatHelpModeTitle formats a mode ID into a human-readable section heading.
func FormatHelpModeTitle(modeID string) string {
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
	case "paste":
		return "Paste Mode"
	case "search":
		return "Search Mode"
	case "dot":
		return "Focused Dot"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor.trait."); ok {
		return TitleWords(rest) + " Trait Mode"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor.page."); ok {
		if pg, reg, hasSub := strings.Cut(rest, "."); hasSub {
			return TitleWords(pg) + " " + TitleWords(reg) + " Mode"
		}
		return TitleWords(rest) + " Page Mode"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor."); ok {
		return TitleWords(rest) + " Mode"
	}
	return TitleWords(modeID) + " Mode"
}

// TitleWords capitalizes underscore/hyphen/dot-separated tokens into space-separated title words.
func TitleWords(raw string) string {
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

// HelpRingStyle returns the right-aligned cue pill text and palette tone for a help mode ring.
func HelpRingStyle(ring HelpRing) (cue, tone string) {
	switch ring {
	case HelpRingFocused:
		return "THIS RECORD", "amber"
	case HelpRingNoun:
		return "THIS RECORD", "cyan"
	case HelpRingSubPage:
		return "SUB-PAGE", "violet"
	case HelpRingPage:
		return "THIS PAGE", "blue"
	case HelpRingTrait:
		return "TRAIT", "emerald"
	case HelpRingMajor:
		return "MAJOR", "cyan"
	case HelpRingGlobal:
		return "GLOBAL", "blue"
	default:
		return "OTHER", "muted"
	}
}

// HelpCoarseScopeTone returns the badge tone for ungrouped coarse scope rows.
func HelpCoarseScopeTone(scope keymap.Scope) string {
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

// RelatedScopeSubtitle joins distinct noun prefixes represented in a related-scope action run.
func RelatedScopeSubtitle(specs []catalog.ActionSpec) string {
	seen := make(map[string]bool, len(specs))
	var nouns []string
	for _, sp := range specs {
		noun := strings.TrimSpace(sp.Noun)
		if noun == "" {
			noun = keymap.ActionPrefix(sp.ID)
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

// ActionScopeMeta builds the section header metadata for one ContextChain scope group.
func ActionScopeMeta(scope keymap.Scope, relatedSpecs []catalog.ActionSpec, pageName, recLine1, recLine2, recTone string) ScopeHeader {
	switch scope {
	case keymap.ScopeNoun:
		return ScopeHeader{
			Scope:    scope,
			Title:    cmp.Or(recLine1, "Focused Record"),
			Subtitle: recLine2,
			Cue:      "THIS RECORD",
			Tone:     cmp.Or(recTone, "amber"),
		}
	case keymap.ScopeRelated:
		return ScopeHeader{
			Scope:    scope,
			Title:    "Related",
			Subtitle: RelatedScopeSubtitle(relatedSpecs),
			Cue:      "RELATED",
			Tone:     "violet",
		}
	case keymap.ScopePage:
		return ScopeHeader{
			Scope:    scope,
			Title:    cmp.Or(TitleWords(pageName), "This Page"),
			Subtitle: pageName,
			Cue:      "THIS PAGE",
			Tone:     "blue",
		}
	case keymap.ScopeGlobal:
		return ScopeHeader{
			Scope:    scope,
			Title:    "Global",
			Subtitle: "anywhere",
			Cue:      "GLOBAL",
			Tone:     "emerald",
		}
	default:
		return ScopeHeader{
			Scope:    scope,
			Title:    "Other",
			Subtitle: "catalog",
			Cue:      "OTHER",
			Tone:     "muted",
		}
	}
}

var pageRenderedNouns = map[string][]string{
	"tasks":          {"task", "lane", "pane", "turn"},
	"agents":         {"pane", "task"},
	"questions":      {"decision", "question"},
	"pipelines":      {"pipeline", "run", "step"},
	"lanes":          {"lane"},
	"releases":       {"release", "release_part"},
	"release_timing": {"release", "release_part", "run"},
	"qa_review":      {"qa_review"},
	"agent_tasks":    {"agent_task"},
	"release":        {"release", "release_part", "change"},
	"feed":           {"turn", "pane", "summary_report"},
	"focus":          {"task", "pane", "decision", "summary_report"},
	"today":          {"task", "document", "pomodoro"},
	"checklists":     {"checklist", "checklist_item"},
	"schedules":      {"schedule", "pomodoro", "pipeline"},
	"data":           {"noun", "task", "project"},
	"config":         {"setting", "binding", "noun", "view", "harness"},
	"show":           {"view", "noun"},
	"coordination":   {"lane", "worktree", "repo", "pane"},
	"whatsnew":       {"change"},
	"my_questions":   {"question"},
	"dirty":          {"worktree", "repo", "lane", "pane"},
	"worktrees":      {"worktree", "repo", "lane", "pane"},
	"repos":          {"repo", "worktree", "lane", "pane"},
	"branches":       {"repo", "worktree"},
	"flat_branches":  {"repo", "worktree", "lane"},
	"usage":          {"provider_usage"},
	"dashboard":      {"agent_task", "turn", "question", "task", "pane", "lane", "run", "link", "prompt", "checklist", "checklist_item"},
	"sandbox":        {"binding", "mode"},
}

// RenderedNounSchemasForPage returns the ordered, deduplicated noun schemas rendered on
// pageName, always including focusedKind when present in schemas.
func RenderedNounSchemasForPage(schemas []domain.NounSchema, pageName, focusedKind string) []domain.NounSchema {
	byKind := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		k := strings.ToLower(strings.TrimSpace(sc.Kind))
		if k != "" {
			byKind[k] = sc
		}
	}
	pg := strings.ToLower(strings.TrimSpace(pageName))
	fk := strings.ToLower(strings.TrimSpace(focusedKind))

	seen := make(map[string]bool)
	out := make([]domain.NounSchema, 0, len(pageRenderedNouns[pg])+1)
	addKind := func(kind string) {
		k := strings.ToLower(strings.TrimSpace(kind))
		if k == "" || seen[k] {
			return
		}
		sc, ok := byKind[k]
		if !ok {
			return
		}
		seen[k] = true
		out = append(out, sc)
	}
	for _, kind := range pageRenderedNouns[pg] {
		addKind(kind)
	}
	if fk != "" {
		addKind(fk)
	}
	return out
}

// ContextualSettingGroupMeta computes the section header metadata for one contextual setting row.
func ContextualSettingGroupMeta(cs settings.Contextual, pageName, focusedKind string) (group, subtitle, ring, tone string) {
	pg := strings.ToLower(strings.TrimSpace(pageName))
	fk := strings.ToLower(strings.TrimSpace(focusedKind))
	sc := strings.ToLower(strings.TrimSpace(cs.Scope))
	switch {
	case fk != "" && fk != pg && sc == fk && cs.Priority <= 1:
		return TitleWords(fk), "focused record", "THIS RECORD", "amber"
	case pg != "" && sc == pg && cs.Priority <= 1:
		return TitleWords(pg) + " Settings", pg, "THIS PAGE", "blue"
	case sc == "global" && cs.Priority == 2:
		return "Global & Appearance", "ui.*", "GLOBAL", "emerald"
	default:
		return "Other Pages", "all pages", "OTHER", "muted"
	}
}
