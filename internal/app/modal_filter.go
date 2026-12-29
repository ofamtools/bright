package app

import (
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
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
	case "substring", "substr":
		return filterModeSubstring
	case "regex", "regexp":
		return filterModeRegex
	case "exact":
		return filterModeExact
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
	var out []overlayActionItem
	for _, e := range entries {
		if _, ok := matcher.MatchFields(e.spec.Title, e.spec.ID, actionHaystack(e.spec, e.key)); ok {
			out = append(out, e)
		}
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

// filterModeFor is the mode in effect for a kind. A mode that is only for another kind, such as
// the key of a binding, gives way to the first one that fits.
func (q *searching) filterModeFor(kind string) domain.FilterModeSpec {
	mode := domain.ResolveFilterMode(q.lib.applicableFilterModes(kind), string(q.activeModalFilterMode()))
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
	next := domain.CycleFilterMode(a.lib.applicableFilterModes(kind), string(a.search.activeModalFilterMode()))
	return a.setModalFilterMode(filterMode(next.ID))
}

// filterModeMessage names the mode that filters here now.
func (a *App) filterModeMessage() string {
	kind, _ := a.filterKind()
	return "Filter mode -> " + strings.ToLower(a.search.filterModeFor(kind).Name)
}

func (c *chrome) drawModalFilterBar(x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, pal render.Palette) {
	picker.DrawFilterBar(c.screen, x, y, iw, insertTag, insert, buf, c.search.filterModeFor("*"), pal)
}

// drawSearchLine is the bottom line while a search is typed: the text, the mode that filters and
// the keys. The mode stays in view beside a long text.
func (a *App) drawSearchLine(y, w int, pal render.Palette) {
	box, keys := a.searchBox(), "(enter apply · esc clear · Readline)"
	badge, color, badgeW := "", "", 0
	if kind, on := a.filterKind(); on {
		badge, color = domain.CompileFilterMode(a.search.filterModeFor(kind), box.Text).Badge()
		badgeW = runewidth.StringWidth(badge) + 3
		keys = "(" + page.FormatKeyHint(newPageSnapshot(a), " · ",
			page.KeyHint{Key: "enter", Label: "apply"},
			page.KeyHint{Key: "esc", Label: "clear"},
			page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode"},
			page.KeyHint{Action: "ui.search_style.toggle", Mode: "insert", Label: "search or filter"},
			page.KeyHint{Label: "Readline"},
		) + ")"
	}
	text, caret := windowLine(box.Text, box.Caret, max(2, w-5-badgeW))
	x := a.screen.DrawText(1, y, w-2, "/ "+text+"  ", pal.Amber, pal.Surface, vt.AttrBold)
	if badge != "" {
		x = a.screen.DrawBadge(x, y, w-1, badge, pal.Bg, pal.SemanticColor(color), true) + 1
	}
	a.screen.DrawTruncated(x, y, max(0, w-1-x), keys, pal.Amber, pal.Surface, vt.AttrBold)
	a.screen.SetCursor(3+caret, y, true)
}
