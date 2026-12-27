package focus

import (
	"encoding/json"
	"slices"

	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Filter string    `json:"filter"`
	Row    list.Kept `json:"row"`
}

func rowID(all []item) func(int) string {
	return func(i int) string { return all[i].section + "/" + all[i].record.Ref().String() }
}

func (p *Page) Keep(s page.Snapshot) any {
	all := items(p.filter, s)
	return kept{Filter: p.filter.name(), Row: p.cursor.Keep(len(all), rowID(all))}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.filter = filter(max(0, slices.Index(filterNames, k.Filter)))
	p.filterCursor = p.filter
	all := items(p.filter, s)
	p.cursor.Return(k.Row, len(all), rowID(all))
}
