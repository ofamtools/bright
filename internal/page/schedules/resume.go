package schedules

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Row list.Kept `json:"row"`
}

func rowID(all []domain.Record) func(int) string {
	return func(i int) string { return all[i].Ref().String() }
}

func (p *Page) Keep(s page.Snapshot) any {
	all := rows(s)
	return kept{p.cursor.Keep(len(all), rowID(all))}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if page.ReadKept(raw, &k) {
		all := rows(s)
		p.cursor.Return(k.Row, len(all), rowID(all))
	}
}
