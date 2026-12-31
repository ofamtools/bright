package app

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

type filterMode string

const (
	filterModeFuzzy     filterMode = "fuzzy"
	filterModeSubstring filterMode = "substring"
	filterModeRegex     filterMode = "regex"
	filterModeExact     filterMode = "exact"
	filterModeFacet     filterMode = "facet"
)

// filterChoice is the mode chosen with the filter-mode key. Changing the setting later wins over it.
type filterChoice struct{ mode, setting filterMode }

func (c *filterChoice) choose(mode, setting filterMode) { c.mode, c.setting = mode, setting }

func (c *filterChoice) current(setting filterMode) filterMode {
	if c.mode != "" && c.setting == setting {
		return c.mode
	}
	return setting
}

func (c *filterChoice) keep() keptMode    { return keptMode{string(c.mode), string(c.setting)} }
func (c *filterChoice) resume(k keptMode) { c.choose(filterMode(k.Mode), filterMode(k.Setting)) }

// listSearch is what the lists of the shared search were loaded with.
type listSearch struct{ text, mode string }

func (q *searching) listSearch() listSearch {
	text := q.ui.pageSearch()
	if text == "" || q.keepsRows() {
		return listSearch{}
	}
	return listSearch{text: text, mode: q.filterModeFor("*").ID}
}

func parseFilterMode(raw string) filterMode {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case "", "fuzzy":
		return filterModeFuzzy
	case "substring", "substr", "contains":
		return filterModeSubstring
	case "regex", "regexp":
		return filterModeRegex
	case "exact":
		return filterModeExact
	case "facet", "structured", "query":
		return filterModeFacet
	default:
		return filterMode(s)
	}
}

func actionHaystack(sp catalog.ActionSpec, key string) string {
	return sp.ID + " " + sp.Title + " " + sp.Description + " " + sp.Mode + " " + key
}

func rankFilterMatches[T any](items []T, mode domain.FilterModeSpec, query string, fields func(T) (string, string, string)) []T {
	matcher := domain.CompileFilterMode(mode, query)
	if matcher.IsEmpty() {
		return items
	}
	type scored struct {
		item  T
		score int
	}
	var hits []scored
	for _, it := range items {
		t, id, hay := fields(it)
		if sc, ok := matcher.MatchFields(t, id, hay); ok {
			hits = append(hits, scored{item: it, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]T, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

func filterActionsWithMode(specs []catalog.ActionSpec, mode domain.FilterModeSpec, query string) []catalog.ActionSpec {
	return rankFilterMatches(specs, mode, query, func(sp catalog.ActionSpec) (string, string, string) {
		return sp.Title, sp.ID, actionHaystack(sp, sp.DefaultKey)
	})
}

func filterActionEntriesInPlace(entries []overlayActionItem, mode domain.FilterModeSpec, query string) []overlayActionItem {
	matcher := domain.CompileFilterMode(mode, query)
	if matcher.IsEmpty() {
		return entries
	}
	type scored struct {
		item  overlayActionItem
		score int
	}
	var hits []scored
	for _, e := range entries {
		if sc, ok := matcher.MatchFields(e.spec.Title, e.spec.ID, actionHaystack(e.spec, e.key)); ok {
			hits = append(hits, scored{item: e, score: sc})
		}
	}
	// Preserve scope grouping and keep each action prefix contiguous within a scope,
	// ranking prefix groups by their best match score and entries within each prefix
	// by match score so Title/ID matches always outrank description-only matches.
	for start := 0; start < len(hits); {
		end := start + 1
		for end < len(hits) && hits[end].item.scope == hits[start].item.scope {
			end++
		}
		seg := hits[start:end]
		type prefixGroup struct {
			prefix   string
			maxScore int
			items    []scored
		}
		var groups []prefixGroup
		idxByPrefix := map[string]int{}
		for _, h := range seg {
			pfx := keymap.ActionPrefix(h.item.spec.ID)
			idx, ok := idxByPrefix[pfx]
			if !ok {
				idx = len(groups)
				idxByPrefix[pfx] = idx
				groups = append(groups, prefixGroup{prefix: pfx, maxScore: h.score})
			}
			if h.score > groups[idx].maxScore {
				groups[idx].maxScore = h.score
			}
			groups[idx].items = append(groups[idx].items, h)
		}
		sort.SliceStable(groups, func(i, j int) bool { return groups[i].maxScore > groups[j].maxScore })
		pos := 0
		for _, g := range groups {
			sort.SliceStable(g.items, func(i, j int) bool { return g.items[i].score > g.items[j].score })
			for _, h := range g.items {
				seg[pos] = h
				pos++
			}
		}
		start = end
	}
	out := make([]overlayActionItem, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

func filterActionEntriesWithMode(entries []overlayActionItem, mode domain.FilterModeSpec, query string) []overlayActionItem {
	return rankFilterMatches(entries, mode, query, func(e overlayActionItem) (string, string, string) {
		return e.spec.Title, e.spec.ID, actionHaystack(e.spec, e.key)
	})
}

func (l *library) applicableFilterModes(targetKind string) []domain.FilterModeSpec {
	return domain.ApplicableFilterModes(l.latestRecords("filter_mode", 200), targetKind)
}

// filterKind is what the filter that is open filters: a kind of record, or "*" for any. It is
// false where nothing filters by the app's mode, so that no key or label offers one there.
func (a *App) filterKind() (kind string, on bool) {
	if f, open := a.dialogFacts(); open {
		return f.ModeFor, f.ModeFor != ""
	}
	if on := a.ui.currentOverlay(); on == overlayPalette || on == overlayActions {
		return "*", true
	}
	if a.ui.tasksModalOpen() {
		if f, ok := a.modalFacts(overlayTasks); ok && f.ModeFor != "" {
			return f.ModeFor, a.ui.isSearchEditing() || (!f.Editing && a.searchBox().Text != "")
		}
		return "", false
	}
	if a.ui.currentOverlay() == overlayFiles {
		if f, ok := a.modalFacts(overlayFiles); ok && f.ModeFor != "" {
			return f.ModeFor, true
		}
		return "", false
	}
	f, _ := a.hostedFacts()
	if a.ui.hasOverlay() || f.ModeFor == "" {
		return "", false
	}
	return f.ModeFor, a.ui.isSearchEditing() || !a.ui.typing() && a.searchBox().Text != ""
}

func (u *uiState) unifiedFilterModesEnabled() bool {
	return u.settingBool(domain.UnifiedFilterModesSetting, true)
}

func (q *searching) applicableFilterModes(targetKind string) []domain.FilterModeSpec {
	modes := q.lib.applicableFilterModes(targetKind)
	if q.ui.unifiedFilterModesEnabled() {
		return modes
	}
	legacy := slices.DeleteFunc(slices.Clone(modes), func(m domain.FilterModeSpec) bool {
		return m.ID == "exact" || m.ID == "facet"
	})
	if len(legacy) == 0 {
		return modes
	}
	return legacy
}

// filterModeFor is the mode in effect for a kind. A mode that is only for another kind, such as
// the key of a binding, gives way to the first one that fits.
func (q *searching) filterModeFor(kind string) domain.FilterModeSpec {
	mode := domain.ResolveFilterMode(q.applicableFilterModes(kind), string(q.activeModalFilterMode()))
	if q.keepsRows() {
		return mode.KeepingRows()
	}
	return mode
}

// activeModalFilterMode is the mode that the user chose last, with the filter-mode key or in settings.
func (q *searching) activeModalFilterMode() filterMode {
	return q.chosenMode.current(q.ui.filterModeSetting())
}

func (u *uiState) filterModeSetting() filterMode {
	return parseFilterMode(u.settingString("ui.modal_filter_mode", string(filterModeFuzzy)))
}

func (a *App) setModalFilterMode(mode filterMode) filterMode {
	mode = parseFilterMode(string(mode))
	a.chosenMode.choose(mode, a.ui.filterModeSetting())
	a.filterChanged()
	return mode
}

// filterChanged lets what is open begin at its first row: other rows may match now.
func (a *App) filterChanged() {
	a.ui.resetOverlayIndex()
	if _, on := a.filterKind(); !on {
		return
	}
	if a.over.dialogOpen() {
		a.tellOpenModal(page.Command{Name: "reset"})
	} else if _, own := a.pageSearchBox(); own && !a.ui.hasOverlay() {
		a.tellShown(page.Search{Op: searchbox.OpModeChanged})
	}
}

func (a *App) cycleModalFilterMode() filterMode {
	kind, _ := a.filterKind()
	return a.cycleFilterModeOf(kind)
}

func (a *App) cycleFilterModeOf(kind string) filterMode {
	next := domain.CycleFilterMode(a.search.applicableFilterModes(kind), string(a.search.activeModalFilterMode()))
	return a.setModalFilterMode(filterMode(next.ID))
}

// filterModeMessage names the mode that filters here now.
func (a *App) filterModeMessage() string {
	kind, _ := a.filterKind()
	return a.filterModeMessageOf(kind)
}

func (a *App) filterModeMessageOf(kind string) string {
	return "Filter mode -> " + strings.ToLower(a.search.filterModeFor(kind).Name)
}

func (c *chrome) drawModalFilterBar(x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, matched, total int, modeKey string, pal render.Palette) {
	picker.DrawFilterBarRich(c.screen, x, y, iw, insertTag, insert, buf, c.search.filterModeFor("*"), matched, total, c.ui.unifiedFilterModesEnabled(), modeKey, pal)
}

func (a *App) filterMatchCounts(kind, query string) (matched, total int, ok bool) {
	t := a.motionTarget(a.baseFacts())
	if !motionTargetHasCursor(t) {
		return 0, 0, false
	}
	if a.search.keepsRows() {
		total = t.size
		if strings.TrimSpace(query) == "" {
			return total, total, total > 0
		}
		matcher := domain.CompileFilterMode(a.search.filterModeFor(kind).Narrowing(), query)
		if rows, known := a.matchingRows(matcher); known {
			return len(rows), total, true
		}
		return total, total, total > 0
	}
	matched = t.size
	total = -1
	if kind != "" && kind != "*" {
		if c := a.ui.countRecords(kind); c >= matched && c > 0 {
			total = c
		}
	} else if a.ui.currentPage() == pageTasks {
		if c := len(a.ui.cachedTasks()); c >= matched && c > 0 {
			total = c
		}
	}
	return matched, total, true
}

func formatFilterCount(matched, total int) string {
	if total >= matched && total > 0 {
		return fmt.Sprintf("%d / %d", matched, total)
	}
	return fmt.Sprintf("%d", matched)
}

// drawActiveFilterBar draws a clickable filter-mode pill, active facet chips, and live match count
// in the bottom bar when a page filter is applied in normal mode.
func (a *App) drawActiveFilterBar(x, y, sw int, pal render.Palette) int {
	if !a.ui.unifiedFilterModesEnabled() || a.ui.hasOverlay() {
		return x
	}
	kind, on := a.filterKind()
	if !on {
		return x
	}
	query := strings.TrimSpace(a.searchBox().Text)
	if query == "" {
		return x
	}
	limit := max(x, sw-36)
	matcher := domain.CompileFilterMode(a.search.filterModeFor(kind), query)
	badge, color := matcher.PillBadge(page.FilterModeKey(newPageSnapshot(a), "normal"))
	if x+runewidth.StringWidth(badge)+3 <= limit {
		x = a.screen.DrawBadgeHit(x, y, limit, badge, pal.Bg, pal.SemanticColor(color), true, render.HitZone{
			Scope: "shell", Kind: "filter_mode", ID: "cycle",
		}) + 1
	}
	if matched, total, ok := a.filterMatchCounts(kind, query); ok {
		cntLbl := formatFilterCount(matched, total)
		if x+runewidth.StringWidth(cntLbl)+3 <= limit {
			cntFG := pal.TextDim
			if matched == 0 && total > 0 {
				cntFG = pal.Rose
			}
			x = a.screen.DrawBadge(x, y, limit, cntLbl, cntFG, pal.SurfaceHi, false) + 1
		}
	}
	for _, pill := range matcher.FacetPills() {
		if x+runewidth.StringWidth(pill.Label)+3 > limit {
			break
		}
		x = a.screen.DrawBadge(x, y, limit, pill.Label, pal.Bg, pal.SemanticColor(pill.Color), true) + 1
	}
	return x + 1
}

// drawSearchLine is the bottom line while a search is typed: the text, the clickable mode pill,
// active facet chips, live match count, and keys. The mode stays in view beside a long text.
func (a *App) drawSearchLine(y, w int, pal render.Palette) {
	box, keys := a.searchBox(), "(enter apply · esc clear · Readline)"
	unified := a.ui.unifiedFilterModesEnabled()
	badge, color, countLbl := "", "", ""
	var pills []domain.FacetPill
	extraW := 0
	if kind, on := a.filterKind(); on {
		snap := newPageSnapshot(a)
		matcher := domain.CompileFilterMode(a.search.filterModeFor(kind), box.Text)
		if unified {
			badge, color = matcher.PillBadge(page.FilterModeKey(snap, "insert"))
			pills = matcher.FacetPills()
			if matched, total, ok := a.filterMatchCounts(kind, box.Text); ok {
				countLbl = formatFilterCount(matched, total)
				extraW += runewidth.StringWidth(countLbl) + 3
			}
			for _, p := range pills {
				extraW += runewidth.StringWidth(p.Label) + 3
			}
			keys = "(" + page.FormatKeyHint(snap, " · ",
				page.KeyHint{Key: "enter", Label: "apply"},
				page.KeyHint{Key: "esc", Label: "clear"},
				page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode", Compact: true},
				page.KeyHint{Action: "ui.search_style.toggle", Mode: "insert", Label: "style"},
			) + ")"
		} else {
			badge, color = matcher.Badge()
			keys = "(" + page.FormatKeyHint(snap, " · ",
				page.KeyHint{Key: "enter", Label: "apply"},
				page.KeyHint{Key: "esc", Label: "clear"},
				page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode"},
				page.KeyHint{Action: "ui.search_style.toggle", Mode: "insert", Label: "search or filter"},
				page.KeyHint{Label: "Readline"},
			) + ")"
		}
		extraW += runewidth.StringWidth(badge) + 3
	}
	text, caret := windowLine(box.Text, box.Caret, max(8, w-5-min(extraW, w/2)))
	x := a.screen.DrawText(1, y, w-2, "/ "+text+"  ", pal.Amber, pal.Surface, vt.AttrBold)
	if badge != "" {
		x = a.screen.DrawBadgeHit(x, y, w-1, badge, pal.Bg, pal.SemanticColor(color), true, render.HitZone{
			Scope: "shell", Kind: "filter_mode", ID: "cycle",
		}) + 1
	}
	for _, pill := range pills {
		if x+runewidth.StringWidth(pill.Label)+3 >= w-1 {
			break
		}
		x = a.screen.DrawBadge(x, y, w-1, pill.Label, pal.Bg, pal.SemanticColor(pill.Color), true) + 1
	}
	if countLbl != "" && x+runewidth.StringWidth(countLbl)+3 < w-1 {
		x = a.screen.DrawBadge(x, y, w-1, countLbl, pal.TextDim, pal.SurfaceHi, false) + 1
	}
	a.screen.DrawTruncated(x, y, max(0, w-1-x), keys, pal.Amber, pal.Surface, vt.AttrBold)
	a.screen.SetCursor(3+caret, y, true)
}
