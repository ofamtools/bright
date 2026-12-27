package helpers

import (
	"encoding/json"
	"maps"
	"slices"

	"bright/internal/page"
)

type kept struct {
	Row    string          `json:"row,omitempty"`
	Hidden map[string]bool `json:"hidden,omitempty"`
	Show   string          `json:"show,omitempty"`
	Open   int64           `json:"open,omitempty"`
	Whole  bool            `json:"whole,omitempty"`
	Scroll int             `json:"scroll,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{p.at, p.hidden, p.show, p.open, p.whole, p.scroll}
	if p.back != nil {
		k.Row, k.Scroll = p.back.Row, p.back.Scroll
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.hidden, k.Hidden)
	if slices.Contains([]string{showAll, showAtWork, showWrong}, k.Show) {
		p.show = k.Show
	}
	p.open, p.whole, p.back = max(0, k.Open), k.Whole, &k
}

// goBack goes to the row and the line of before an update, once the calls are read.
func (p *Page) goBack() {
	if p.back == nil || p.open > 0 && p.call.ID != p.open {
		return
	}
	p.at, p.scroll, p.back = p.back.Row, max(0, p.back.Scroll), nil
}
