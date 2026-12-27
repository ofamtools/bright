package nouns

import (
	"encoding/json"

	"bright/internal/page"
	"bright/internal/page/list"
)

type kept struct {
	Kind    string    `json:"kind"`
	Row     list.Kept `json:"row"`
	Search  string    `json:"search,omitempty"`
	Side    string    `json:"side"`
	Stop    string    `json:"stop"`
	Prop    int       `json:"prop,omitempty"`
	Page    int       `json:"page,omitempty"`
	Action  list.Kept `json:"action"`
	Missing list.Kept `json:"missing"`
	Sort    string    `json:"sort,omitempty"`
	Mode    string    `json:"mode,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	return kept{
		Kind: p.kind, Row: p.nouns.Keep(0, nil), Search: p.search.Text(), Side: p.side, Stop: p.stop, Prop: p.propIdx, Page: p.pageIdx,
		Action: p.actions.Keep(0, nil), Missing: p.missing.Keep(0, nil), Sort: p.sortMode, Mode: p.modeFilter,
	}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.kind = k.Kind
	p.nouns.Return(k.Row, 0, nil)
	if k.Sort != "" {
		p.sortMode = k.Sort
	}
	if k.Mode != "" {
		p.modeFilter = k.Mode
	}
	p.refresh(s)
	if p.kind != k.Kind || !p.det.known() {
		return // the noun is gone: its neighbour is chosen
	}
	if k.Side == sideContent && k.Stop != "" {
		p.side, p.stop = sideContent, k.Stop
	}
	p.propIdx, p.pageIdx = max(0, k.Prop), max(0, k.Page)
	p.actions.Return(k.Action, 0, nil)
	p.missing.Return(k.Missing, 0, nil)
	p.settle()
}
