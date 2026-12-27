package activity

import (
	"encoding/json"

	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Category string    `json:"category"`
	Search   string    `json:"search,omitempty"`
	Row      list.Kept `json:"row"`
}

func rowID(t timeline) func(int) string {
	return func(i int) string { return t.entries[i].rec.Ref().String() }
}

func (p *Page) Keep(s page.Snapshot) any {
	tl := p.timeline(s)
	return kept{Category: p.category.key(), Search: p.searchText(), Row: p.rows.Keep(len(tl.entries), rowID(tl))}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	for c := catAll; c < catCount; c++ {
		if c.key() == k.Category {
			p.category = c
		}
	}
	p.search.Return(k.Search)
	tl := p.timeline(s)
	p.rows.Return(k.Row, len(tl.entries), rowID(tl))
}
