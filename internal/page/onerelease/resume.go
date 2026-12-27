package onerelease

import (
	"encoding/json"
	"maps"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Release string          `json:"release"`
	Row     list.Kept       `json:"row"`
	Open    map[string]bool `json:"open,omitempty"`
}

func (p *Page) rowID(i int) string {
	r, _ := p.rows.at(i)
	return r.id()
}

func (p *Page) Keep(s page.Snapshot) any {
	p.refresh(s)
	return kept{Release: p.id, Row: p.list.Keep(p.rows.size(), p.rowID), Open: p.open}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.open, k.Open)
	p.show(domain.Ref{Kind: "release", ID: k.Release})
	p.refresh(s)
	p.list.Return(k.Row, p.rows.size(), p.rowID)
	p.focus = k.Row.ID
	p.refresh(s)
}
