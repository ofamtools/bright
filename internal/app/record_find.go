package app

import (
	"context"

	"bright/internal/domain"
	"bright/internal/store"
)

// recordFinder keeps the records of the last query, because a page asks for the same ones
// several times per frame.
type recordFinder struct {
	query  domain.Query
	rows   []domain.Record
	loaded bool
}

// find lists a noun's records. Nouns that set bright up come in ID order.
func (f *recordFinder) find(st *store.Store, kind, search string, archived bool) []domain.Record {
	q := domain.Query{Kind: kind, Search: search, IncludeArchived: archived}
	if f.loaded && f.query.Kind == kind && f.query.Search == search && f.query.IncludeArchived == archived {
		return f.rows
	}
	if search == "" {
		switch kind {
		case "binding", "mode", "setting", "theme", "profile", "harness", "noun", "tag":
			q.SortBy = "id"
		}
	}
	rows, _ := st.List(context.Background(), q)
	if kind == "binding" && search == "" {
		sortBindings(rows)
	}
	f.query, f.rows, f.loaded = q, rows, true
	return rows
}

// forget makes the next find read the store again.
func (f *recordFinder) forget() { *f = recordFinder{} }

func (a *App) findRecords(kind, search string) []domain.Record {
	return a.found.find(a.store, kind, search, a.settingBool("ui.show_archived", false))
}
