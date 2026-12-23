package app

import (
	"sort"

	"bright/internal/catalog"
	"bright/internal/page"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/textedit"
)

type filterMode string

const (
	filterModeFuzzy     filterMode = "fuzzy"
	filterModeSubstring filterMode = "substring"
	filterModeRegex     filterMode = "regex"
)

func parseFilterMode(raw string) filterMode {
	return filterMode(picker.ParseFilterMode(raw))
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

func filterPickerItemsWithMode(items []picker.Item, mode filterMode, query string) []picker.Item {
	return picker.FilterItems(items, string(mode), query)
}

func filterActionsWithMode(specs []catalog.ActionSpec, mode filterMode, query string) []catalog.ActionSpec {
	matcher := picker.CompileFilter(string(mode), query)
	if matcher.IsEmpty() {
		return specs
	}
	type scored struct {
		spec  catalog.ActionSpec
		score int
	}
	var hits []scored
	for _, sp := range specs {
		hay := sp.ID + " " + sp.Title + " " + sp.Description + " " + sp.Mode
		if sc, ok := matcher.Match(sp.ID, sp.Title, hay); ok {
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
	if f, ok := a.dialogFacts(); ok && f.Extra["filterable"] == "true" {
		return true
	}
	switch a.ui.overlay {
	case overlayPalette, overlayActions:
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
	if f, ok := a.dialogFacts(); ok && f.Extra["filterable"] == "true" {
		a.tellModal(page.Command{Name: "reset"})
	}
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

func (a *App) drawModalFilterBar(x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, pal render.Palette) {
	picker.DrawFilterBar(a.screen, x, y, iw, insertTag, insert, buf, string(a.activeModalFilterMode()), pal)
}
