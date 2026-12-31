package app

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const defaultFindCacheMaxEntries = 64

type findKey struct {
	kind     string
	search   string
	mode     string
	archived bool
}

// findSortBy returns the default sort property for unfiltered find queries.
func findSortBy(kind string) string {
	switch kind {
	case "binding", "mode", "setting", "theme", "profile", "harness", "noun", "tag":
		return "id"
	}
	return ""
}

// recordFinder keeps query results until forget is called, because a page asks for the
// same record lists several times per frame across multiple sections.
type recordFinder struct {
	cache map[findKey][]domain.Record
}

// find lists a noun's records. Nouns that set Mabuchii up come in ID order.
func (f *recordFinder) find(from *store.Window, kind, search string, mode domain.FilterModeSpec, archived bool) []domain.Record {
	return f.findBounded(from, kind, search, mode, archived, defaultFindCacheMaxEntries)
}

func (f *recordFinder) findBounded(from *store.Window, kind, search string, mode domain.FilterModeSpec, archived bool, maxEntries int) []domain.Record {
	if mode.KeepsRows() {
		search = ""
	}
	key := findKey{kind: kind, search: search, mode: mode.ID, archived: archived}
	if rows, ok := f.cache[key]; ok {
		return rows
	}
	if from == nil {
		return nil
	}
	q := domain.Query{Kind: kind, Search: search, Mode: mode, IncludeArchived: archived}
	if search == "" {
		q.SortBy = findSortBy(kind)
	}
	rows, _ := from.Query(context.Background(), q)
	if kind == "binding" && search == "" {
		sortBindings(rows)
	}
	if maxEntries <= 0 {
		maxEntries = defaultFindCacheMaxEntries
	}
	if f.cache == nil || len(f.cache) >= maxEntries {
		f.cache = map[findKey][]domain.Record{}
	}
	f.cache[key] = rows
	return rows
}

// forget makes the next find read the store again.
func (f *recordFinder) forget() { f.cache = nil }

func (f *recordFinder) size() int { return len(f.cache) }

func (q *searching) findRecords(kind, search string) []domain.Record {
	mode := q.filterModeFor(kind)
	archived := q.ui.settingBool("ui.show_archived", false)
	if search == "" || mode.KeepsRows() {
		if rows, ok := q.ui.reusableList(kind, archived); ok {
			return rows
		}
	}
	maxEntries := q.ui.settingInt(domain.FindCacheMaxEntriesSetting, defaultFindCacheMaxEntries)
	return q.found.findBounded(q.lib.shown(), kind, search, mode, archived, maxEntries)
}
