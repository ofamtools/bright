package custom

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	ID    string     `json:"id"`
	Found domain.Ref `json:"found"`
	Line  list.Kept  `json:"line"`
}

func (p *Page) Keep(page.Snapshot) any { return kept{p.id, p.found, p.scroll.Keep(0, nil)} }

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if page.ReadKept(raw, &k) {
		p.id, p.found = k.ID, k.Found
		p.scroll.Return(k.Line, 0, nil)
	}
}
