package coordination

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Repo    string    `json:"repo"`
	AllDone bool      `json:"allDone,omitempty"`
	Row     list.Kept `json:"row"`
}

func itemID(b domain.WorkBoard) func(int) string {
	return func(i int) string { return b.Items[i].Ref().String() }
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{Repo: p.repoID, AllDone: p.allDone, Row: p.back}
	if b, _ := p.board(); len(b.Items) > 0 {
		k.Row = p.cursor.Keep(len(b.Items), itemID(b))
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if page.ReadKept(raw, &k) {
		p.repoID, p.allDone, p.back = k.Repo, k.AllDone, k.Row
	}
}
