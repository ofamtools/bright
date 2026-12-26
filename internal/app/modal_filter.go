package app

import (
	"fmt"
	"sort"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/textedit"
)

type filterMode string

const (
	filterModeFuzzy     filterMode = "fuzzy"
	filterModeSubstring filterMode = "substring"
	filterModeRegex     filterMode = "regex"
	filterModeExact     filterMode = "exact"
)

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

func nextFilterMode(m filterMode) filterMode {
	next := domain.CycleFilterMode(domain.ApplicableFilterModes(nil, ""), string(m))
	return filterMode(next.ID)
}

func filterModeLabel(m filterMode) string {
	switch m {
	case filterModeSubstring:
		return "substring"
	case filterModeRegex:
		return "regex"
	case filterModeExact:
		return "exact"
	case "", filterModeFuzzy:
		return "fuzzy"
	default:
		spec := domain.ResolveFilterMode(domain.DefaultFilterModes(), string(m))
		if strings.EqualFold(spec.ID, string(m)) && len(spec.Fields) > 0 {
			return fmt.Sprintf("%s (%s)", spec.Name, strings.Join(spec.Fields, ","))
		}
		return string(m)
	}
}

func filterPickerItemsWithMode(items []picker.Item, mode filterMode, query string) []picker.Item {
	if mode == filterModeFuzzy || mode == filterModeSubstring || mode == filterModeRegex {
		return picker.FilterItems(items, string(mode), query)
	}
	spec := domain.ResolveFilterMode(domain.DefaultFilterModes(), string(mode))
	matcher := domain.CompileFilterMode(spec, query)
	if matcher.IsEmpty() {
		return items
	}
	type scored struct {
		item  picker.Item
		score int
	}
	var hits []scored
	for _, it := range items {
		hay := it.Label + " " + it.ID + " " + it.Detail + " " + it.Badge
		if sc, ok := matcher.MatchFields(it.Label, it.ID, hay); ok {
			hits = append(hits, scored{item: it, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]picker.Item, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

func filterActionsWithMode(specs []catalog.ActionSpec, mode filterMode, query string) []catalog.ActionSpec {
	spec := domain.ResolveFilterMode(domain.DefaultFilterModes(), string(mode))
	matcher := domain.CompileFilterMode(spec, query)
	if matcher.IsEmpty() {
		return specs
	}
	type scored struct {
		spec  catalog.ActionSpec
		score int
	}
	var hits []scored
	for _, sp := range specs {
		hay := sp.ID + " " + sp.Title + " " + sp.Description + " " + sp.Mode + " " + sp.DefaultKey
		if sc, ok := matcher.MatchFields(sp.Title, sp.ID, hay); ok {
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

func filterActionEntriesWithMode(entries []overlayActionItem, mode filterMode, query string) []overlayActionItem {
	spec := domain.ResolveFilterMode(domain.DefaultFilterModes(), string(mode))
	matcher := domain.CompileFilterMode(spec, query)
	if matcher.IsEmpty() {
		return entries
	}
	type scored struct {
		entry overlayActionItem
		score int
	}
	var hits []scored
	for _, e := range entries {
		sp := e.spec
		hay := sp.ID + " " + sp.Title + " " + sp.Description + " " + sp.Mode + " " + e.key
		if sc, ok := matcher.MatchFields(sp.Title, sp.ID, hay); ok {
			hits = append(hits, scored{entry: e, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]overlayActionItem, len(hits))
	for i, h := range hits {
		out[i] = h.entry
	}
	return out
}

func (a *App) applicableFilterModes(targetKind string) []domain.FilterModeSpec {
	return domain.ApplicableFilterModes(a.latestRecords("filter_mode", 200), targetKind)
}

func (a *App) activeFilterTargetKind() string {
	if f, ok := a.dialogFacts(); ok && f.Extra["filterTargetKind"] != "" {
		return f.Extra["filterTargetKind"]
	}
	if !a.ui.hasOverlay() {
		if f, ok := a.hostedFacts(); ok && f.Extra["filterTargetKind"] != "" {
			return f.Extra["filterTargetKind"]
		}
	}
	return ""
}

func (a *App) activeFilterModeSpec() domain.FilterModeSpec {
	return domain.ResolveFilterMode(a.applicableFilterModes(a.activeFilterTargetKind()), string(a.activeModalFilterMode()))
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
	if a.ui.overlay == overlayPalette || a.ui.overlay == overlayActions {
		return true
	}
	return !a.ui.hasOverlay() && a.ui.isSearchEditing()
}

func (a *App) setModalFilterMode(mode filterMode) filterMode {
	mode = parseFilterMode(string(mode))
	a.ui.modalFilterMode = mode
	a.ui.overlayIdx = 0
	if f, ok := a.dialogFacts(); ok && f.Extra["filterable"] == "true" {
		a.tellOpenModal(page.Command{Name: "reset"})
	} else if !a.ui.hasOverlay() && a.ui.isSearchEditing() {
		if _, hasOwn := a.pageSearchBox(); hasOwn {
			a.tellShown(page.Search{Op: searchbox.OpSetModePrefix + string(mode)})
		}
	}
	return mode
}

func (a *App) cycleModalFilterMode() filterMode {
	if !a.ui.hasOverlay() && a.ui.isSearchEditing() {
		if _, hasOwn := a.pageSearchBox(); hasOwn {
			a.tellShown(page.Search{Op: searchbox.OpCycleMode})
			if f, ok := a.hostedFacts(); ok && f.Extra["filterMode"] != "" {
				return a.setModalFilterMode(parseFilterMode(f.Extra["filterMode"]))
			}
		}
	}
	modes := a.applicableFilterModes(a.activeFilterTargetKind())
	next := domain.CycleFilterMode(modes, string(a.activeModalFilterMode()))
	return a.setModalFilterMode(filterMode(next.ID))
}

func (a *App) drawModalFilterBar(x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, pal render.Palette) {
	picker.DrawFilterBar(a.screen, x, y, iw, insertTag, insert, buf, string(a.activeModalFilterMode()), pal)
}
