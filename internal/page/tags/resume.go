package tags

import (
	"encoding/json"
	"slices"

	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Tag    string    `json:"tag"`
	Row    list.Kept `json:"row"`
	Search string    `json:"search,omitempty"`
	Side   string    `json:"side"`
	Part   string    `json:"part,omitempty"`
	More   string    `json:"more,omitempty"`
	Field  list.Kept `json:"field"`
}

func (p *Page) fieldName(i int) string { return p.shown[i].name() }

func (p *Page) Keep(page.Snapshot) any {
	return kept{
		Tag: p.name, Row: p.tags.Keep(0, nil), Search: p.search.Text(), Side: p.side,
		Part: p.at.key(), More: p.more, Field: p.fields.Keep(len(p.shown), p.fieldName),
	}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.name, p.more = k.Tag, k.More
	p.tags.Return(k.Row, 0, nil)
	p.refresh(s)
	if p.name != k.Tag || k.Tag == "" {
		return // the tag is gone: its neighbour is chosen
	}
	i := slices.IndexFunc(p.parts, func(at part) bool { return at.key() == k.Part })
	if i < 0 {
		return
	}
	p.goTo(p.parts[i])
	p.refresh(s)
	p.fields.Return(k.Field, len(p.shown), p.fieldName)
	p.toSide(k.Side == sideFields)
}
