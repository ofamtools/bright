package config

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Tab    string     `json:"tab"`
	Row    list.Kept  `json:"row"`
	Search string     `json:"search,omitempty"`
	Shown  domain.Ref `json:"shown"`
}

func recordID(rows []domain.Record) func(int) string {
	return func(i int) string { return rows[i].ID }
}

func (p *Page) Keep(s page.Snapshot) any {
	rows := p.records(s)
	return kept{tabs()[p.tab].kind, p.rows.Keep(len(rows), recordID(rows)), p.search.Text(), p.shown}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	for i, t := range tabs() {
		if t.kind == k.Tab {
			p.show(i)
			p.search.Return(k.Search)
			p.shown = k.Shown
			rows := p.records(s)
			p.rows.Return(k.Row, len(rows), recordID(rows))
		}
	}
}
