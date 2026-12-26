package prompts

import (
	"encoding/json"

	"bright/internal/page"
	"bright/internal/page/list"
)

type keptLevel struct {
	Kind  navLevelKind `json:"kind"`
	Key   string       `json:"key,omitempty"`
	Label string       `json:"label,omitempty"`
	From  list.Kept    `json:"from"` // the row above that led here
}

type kept struct {
	Levels  []keptLevel `json:"levels,omitempty"`
	Row     list.Kept   `json:"row"`
	Search  string      `json:"search,omitempty"`
	Preview int         `json:"preview,omitempty"`
}

func rowID(rows []navRow) func(int) string {
	return func(i int) string {
		r := rows[i]
		return string(r.target.level) + " " + r.target.key + " " + r.rec.ID
	}
}

func (p *Page) Keep(s page.Snapshot) any {
	rows := p.rows(s)
	k := kept{Row: p.cursor.Keep(len(rows), rowID(rows)), Search: p.search.Text(), Preview: p.previewScroll}
	for i, kind := range p.levelKinds {
		k.Levels = append(k.Levels, keptLevel{kind, p.levelKeys[i], p.levelLabels[i], p.levelCursors[i].Keep(0, nil)})
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	for _, l := range k.Levels {
		p.cursor.Return(l.From, 0, nil)
		p.pushLevel(navTarget{level: l.Kind, key: l.Key, label: l.Label}, s)
	}
	p.search.Return(k.Search)
	rows := p.rows(s)
	p.cursor.Return(k.Row, len(rows), rowID(rows))
	p.previewScroll = max(0, k.Preview)
}
