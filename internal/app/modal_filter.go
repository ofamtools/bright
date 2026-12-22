package app

import (
	"regexp"
	"sort"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

type filterMode string

const (
	filterModeFuzzy     filterMode = "fuzzy"
	filterModeSubstring filterMode = "substring"
	filterModeRegex     filterMode = "regex"
)

func parseFilterMode(raw string) filterMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "substring", "substr":
		return filterModeSubstring
	case "regex", "regexp":
		return filterModeRegex
	default:
		return filterModeFuzzy
	}
}

func nextFilterMode(m filterMode) filterMode {
	switch m {
	case filterModeFuzzy:
		return filterModeSubstring
	case filterModeSubstring:
		return filterModeRegex
	default:
		return filterModeFuzzy
	}
}

func filterModeLabel(m filterMode) string {
	switch m {
	case filterModeSubstring:
		return "substring"
	case filterModeRegex:
		return "regex"
	default:
		return "fuzzy"
	}
}

func filterModeBadge(m filterMode, query string) (label string, colorToken string) {
	switch m {
	case filterModeSubstring:
		return "SUBSTR", "cyan"
	case filterModeRegex:
		if q := strings.TrimSpace(query); q != "" {
			if _, err := regexp.Compile("(?i)" + q); err != nil {
				return "REGEX!", "rose"
			}
		}
		return "REGEX", "amber"
	default:
		return "FUZZY", "violet"
	}
}

type modalMatcher struct {
	mode     filterMode
	query    string
	lower    string
	re       *regexp.Regexp
	regexErr bool
}

func compileModalFilter(mode filterMode, rawQuery string) modalMatcher {
	m := modalMatcher{
		mode:  parseFilterMode(string(mode)),
		query: strings.TrimSpace(rawQuery),
	}
	m.lower = strings.ToLower(m.query)
	if m.mode == filterModeRegex && m.query != "" {
		re, err := regexp.Compile("(?i)" + m.query)
		if err != nil {
			m.regexErr = true
		} else {
			m.re = re
		}
	}
	return m
}

func (m modalMatcher) isEmpty() bool {
	return m.query == ""
}

func (m modalMatcher) match(primary, id, fullHaystack string) (int, bool) {
	if m.query == "" {
		return 1, true
	}
	switch m.mode {
	case filterModeSubstring:
		pl := strings.ToLower(primary)
		il := strings.ToLower(id)
		if strings.HasPrefix(pl, m.lower) || (il != "" && strings.HasPrefix(il, m.lower)) {
			return 100, true
		}
		if strings.Contains(pl, m.lower) || (il != "" && strings.Contains(il, m.lower)) {
			return 80, true
		}
		if strings.Contains(strings.ToLower(fullHaystack), m.lower) {
			return 50, true
		}
		return 0, false

	case filterModeRegex:
		if m.regexErr || m.re == nil {
			return 0, false
		}
		if m.re.MatchString(primary) || (id != "" && m.re.MatchString(id)) {
			return 100, true
		}
		if m.re.MatchString(fullHaystack) {
			return 50, true
		}
		return 0, false

	default: // filterModeFuzzy
		pl := strings.ToLower(primary)
		il := strings.ToLower(id)
		hl := strings.ToLower(fullHaystack)
		if strings.HasPrefix(pl, m.lower) || (il != "" && strings.HasPrefix(il, m.lower)) {
			return 100, true
		}
		if strings.Contains(pl, m.lower) || (il != "" && strings.Contains(il, m.lower)) {
			return 80, true
		}
		if strings.Contains(hl, m.lower) {
			return 50, true
		}
		if bonus, ok := domain.FuzzySubseq(pl, m.lower); ok {
			return 30 + bonus/5, true
		}
		if il != "" {
			if bonus, ok := domain.FuzzySubseq(il, m.lower); ok {
				return 25 + bonus/5, true
			}
		}
		if fuzzySubseq(hl, m.lower) {
			return 10, true
		}
		return 0, false
	}
}

func filterPickerItemsWithMode(items []pickerItem, mode filterMode, query string) []pickerItem {
	matcher := compileModalFilter(mode, query)
	if matcher.isEmpty() {
		return items
	}
	type scored struct {
		item  pickerItem
		score int
	}
	var hits []scored
	for _, it := range items {
		hay := it.label + " " + it.id + " " + it.detail + " " + it.badge
		if sc, ok := matcher.match(it.label, it.id, hay); ok {
			hits = append(hits, scored{item: it, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]pickerItem, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

func filterActionsWithMode(specs []catalog.ActionSpec, mode filterMode, query string) []catalog.ActionSpec {
	matcher := compileModalFilter(mode, query)
	if matcher.isEmpty() {
		return specs
	}
	type scored struct {
		spec  catalog.ActionSpec
		score int
	}
	var hits []scored
	for _, sp := range specs {
		hay := sp.ID + " " + sp.Title + " " + sp.Description + " " + sp.Mode
		if sc, ok := matcher.match(sp.ID, sp.Title, hay); ok {
			hits = append(hits, scored{spec: sp, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]catalog.ActionSpec, len(hits))
	for i, h := range hits {
		out[i] = h.spec
	}
	return out
}

func (a *App) activeModalFilterMode() filterMode {
	if a.ui.modalFilterMode != "" {
		return a.ui.modalFilterMode
	}
	for _, s := range a.ui.cache.settings {
		if s.ID == "ui.modal_filter_mode" {
			return parseFilterMode(s.StringProp("value"))
		}
	}
	return filterModeFuzzy
}

func (a *App) isFilterableModalOpen() bool {
	switch a.ui.overlay {
	case overlayPalette, overlayActions, overlayPicker:
		return true
	case overlayForm:
		return a.ui.form != nil && a.ui.form.dropdown != nil
	default:
		return false
	}
}

func (a *App) setModalFilterMode(mode filterMode) filterMode {
	mode = parseFilterMode(string(mode))
	a.ui.modalFilterMode = mode
	a.ui.overlayIdx = 0
	if a.ui.form != nil && a.ui.form.dropdown != nil {
		a.ui.form.dropdown.setFilterMode(mode)
		a.ui.form.dropdown.resetCursor()
	}
	return mode
}

func (a *App) cycleModalFilterMode() filterMode {
	next := nextFilterMode(a.activeModalFilterMode())
	return a.setModalFilterMode(next)
}

// drawModalFilterBar renders the unified filter input row shared across Palette,
// Actions, Universal Picker, and Form Dropdowns, preserving the left mode tag
// ("INSERT"/"FILTER"/"NORMAL") and displaying the active filter mode pill
// (FUZZY / SUBSTR / REGEX) on the right side of the bar.
func (a *App) drawModalFilterBar(x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, pal render.Palette) {
	a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
	modeTag := "NORMAL"
	tagFG, tagBG := pal.Cyan, pal.SurfaceHi
	if insertTag == "FILTER" {
		tagFG, tagBG = pal.Bg, pal.Cyan
	}
	if insert {
		modeTag = insertTag
		tagFG, tagBG = pal.Bg, pal.Emerald
	}
	tx := a.screen.DrawBadge(x, y, x+iw, modeTag, tagFG, tagBG, true) + 1

	fMode := a.activeModalFilterMode()
	fLabel, fColToken := filterModeBadge(fMode, buf.String())
	fBadgeW := runewidth.StringWidth(fLabel) + 2
	rightReserve := 0
	if iw-(tx-x) >= fBadgeW+10 {
		rightReserve = fBadgeW + 1
		a.screen.DrawBadge(x+iw-fBadgeW, y, x+iw, fLabel, pal.Bg, pal.SemanticColor(fColToken), true)
	}

	filterW := max(iw-(tx-x)-rightReserve-3, 6)
	visFilter, visCur := windowLine(buf.String(), buf.Cursor(), filterW)
	a.screen.DrawText(tx, y, filterW+2, "> "+visFilter, pal.Amber, pal.Bg, vt.AttrBold)
	if insert {
		a.screen.SetCursor(tx+2+min(visCur, filterW-1), y, true)
	}
}
