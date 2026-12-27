package data

import (
	"encoding/json"
	"maps"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Kind       string                             `json:"kind"`
	Nouns      list.Kept                          `json:"nouns"`
	OnNouns    bool                               `json:"onNouns"`
	Row        list.Kept                          `json:"row"`
	Search     string                             `json:"search,omitempty"`
	Views      map[string]string                  `json:"views,omitempty"`
	Folded     map[string]bool                    `json:"folded,omitempty"`
	Scope      string                             `json:"scope,omitempty"`
	Column     string                             `json:"column,omitempty"`
	Offset     int                                `json:"offset,omitempty"`
	Peek       bool                               `json:"peek,omitempty"`
	Expanded   map[string]map[string]bool         `json:"expanded,omitempty"`
	Widths     map[string]map[string]int          `json:"widths,omitempty"`
	AllCols    map[string]bool                    `json:"allCols,omitempty"`
	SortCol    map[string]string                  `json:"sortCol,omitempty"`
	SortDir    map[string]int                     `json:"sortDir,omitempty"`
	Conditions map[string][]domain.QueryCondition `json:"conditions,omitempty"`
	MatchMode  map[string]string                  `json:"matchMode,omitempty"`
	SavedQuery map[string]string                  `json:"savedQuery,omitempty"`
	SchemaOpen bool                               `json:"schemaOpen,omitempty"`
}

func refAt(rows []domain.Record) func(int) string {
	return func(i int) string { return rows[i].Ref().String() }
}

func (p *Page) Keep(s page.Snapshot) any {
	kind, rows := p.kind(s), p.records(s)
	all := kinds(s)
	k := kept{
		Kind: kind, Nouns: p.nouns.Keep(len(all), func(i int) string { return all[i] }), OnNouns: p.nounsFocus,
		Row: p.rows.Keep(len(rows), refAt(rows)), Search: p.search.Text(), Views: p.viewMode, Folded: p.collapsed,
		Scope: p.scopeOverride, Offset: p.colOffset, Peek: p.peekExpanded, Expanded: p.expandedCols, Widths: p.customWidths,
		AllCols: p.allCols, SortCol: p.sortCol, SortDir: p.sortDir,
		Conditions: p.conditions, MatchMode: p.matchMode, SavedQuery: p.savedQuery, SchemaOpen: p.schemaOpen,
	}
	if cols := p.activeColumns(s, rows); len(cols) > 0 {
		k.Column = cols[p.activeColIndex(cols)]
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	all := kinds(s)
	if !slices.Contains(all, k.Kind) {
		return
	}
	p.nouns.Return(k.Nouns, len(all), func(i int) string { return all[i] })
	p.nounChosen, p.nounsFocus = true, k.OnNouns
	p.search.Return(k.Search)
	maps.Copy(p.viewMode, k.Views)
	maps.Copy(p.collapsed, k.Folded)
	maps.Copy(p.expandedCols, k.Expanded)
	maps.Copy(p.customWidths, k.Widths)
	maps.Copy(p.allCols, k.AllCols)
	maps.Copy(p.sortCol, k.SortCol)
	maps.Copy(p.sortDir, k.SortDir)
	maps.Copy(p.conditions, k.Conditions)
	maps.Copy(p.matchMode, k.MatchMode)
	maps.Copy(p.savedQuery, k.SavedQuery)
	p.scopeOverride, p.peekExpanded, p.schemaOpen = k.Scope, k.Peek, k.SchemaOpen
	rows := p.records(s)
	p.rows.Return(k.Row, len(rows), refAt(rows))
	if at := slices.Index(p.activeColumns(s, rows), k.Column); at >= 0 {
		p.colIdx, p.colOffset = at, max(0, k.Offset)
	}
}
