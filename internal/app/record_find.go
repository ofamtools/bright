package app

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

type findKey struct {
	kind     string
	search   string
	mode     string
	archived bool
}

// recordFinder keeps query results until forget is called, because a page asks for the
// same record lists several times per frame across multiple sections.
type recordFinder struct {
	cache map[findKey][]domain.Record
}

// find lists a noun's records. Nouns that set Mabuchii up come in ID order.
func (f *recordFinder) find(from *store.Window, kind, search string, mode domain.FilterModeSpec, archived bool) []domain.Record {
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
		switch kind {
		case "binding", "mode", "setting", "theme", "profile", "harness", "noun", "tag":
			q.SortBy = "id"
		}
	}
	rows, _ := from.Query(context.Background(), q)
	if kind == "binding" && search == "" {
		sortBindings(rows)
	}
	if f.cache == nil {
		f.cache = map[findKey][]domain.Record{}
	}
	f.cache[key] = rows
	return rows
}

// forget makes the next find read the store again.
func (f *recordFinder) forget() { f.cache = nil }

func (q *searching) findRecords(kind, search string) []domain.Record {
	return q.found.find(q.lib.shown(), kind, search, q.filterModeFor(kind), q.ui.settingBool("ui.show_archived", false))
}
