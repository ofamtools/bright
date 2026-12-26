package noise

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
)

type kept struct {
	Tab     int        `json:"tab,omitempty"`
	Want    domain.Ref `json:"want"`
	WantAt  int        `json:"wantAt,omitempty"`
	Reading int        `json:"reading,omitempty"`
	Open    []string   `json:"open,omitempty"`
}

func (p *Page) Keep(s page.Snapshot) any {
	k := kept{Tab: p.tab, WantAt: p.at[tabWants], Reading: p.at[tabReading], Open: p.open.Names()}
	lines, picks := p.lines(s)
	if len(picks) > 0 {
		k.Want = lines[picks[min(k.WantAt, len(picks)-1)]].want.Opens
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.tab = max(0, min(k.Tab, tabs-1))
	p.open.OpenOnly(k.Open)
	p.at = [tabs]int{tabWants: max(0, k.WantAt), tabReading: max(0, k.Reading)}
	if k.Want.IsZero() {
		return
	}
	lines, picks := p.lines(s)
	for n, i := range picks {
		if lines[i].want.Opens == k.Want {
			p.at[tabWants] = n
		}
	}
}
