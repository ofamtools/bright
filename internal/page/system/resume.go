package system

import (
	"encoding/json"
	"maps"
	"slices"

	"bright/internal/page"
)

type kept struct {
	Side    string            `json:"side"`
	Part    string            `json:"part"`
	Rows    map[string]string `json:"rows,omitempty"` // by part
	Open    map[string]bool   `json:"open,omitempty"`
	CanOnly bool              `json:"canOnly,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{Side: p.side, Part: parts[p.part], Rows: map[string]string{}, Open: p.open, CanOnly: p.canOnly}
	for i, id := range p.at {
		k.Rows[parts[i]] = id
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	if k.Side == sideParts || k.Side == sideRows {
		p.side = k.Side
	}
	p.part = max(0, slices.Index(parts, k.Part))
	for i := range p.at {
		p.at[i] = k.Rows[parts[i]]
	}
	maps.Copy(p.open, k.Open)
	p.canOnly = k.CanOnly
	p.fill()
}
