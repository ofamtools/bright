package audio

import (
	"encoding/json"
	"slices"

	"bright/internal/page"
)

var _ page.Keeper = (*Page)(nil)

type keptAudio struct {
	Part string    `json:"part,omitempty"`
	Side string    `json:"side,omitempty"`
	At   [4]string `json:"at,omitempty"`
}

// Keep persists the active Audio section and selection across hot upgrades (g U).
func (p *Page) Keep(s page.Snapshot) any {
	at := p.at
	if at[p.part] == "" {
		if n := p.rowCount(s); n > 0 {
			at[p.part] = p.rowIDAt(p.lists[p.part].At(n), s)
		}
	}
	return keptAudio{
		Part: parts[p.part],
		Side: p.side,
		At:   at,
	}
}

// Resume restores the Audio page section and selection after an upgrade.
func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k keptAudio
	if !page.ReadKept(raw, &k) {
		return
	}
	if i := slices.Index(parts, k.Part); i >= 0 {
		p.part = i
	}
	if k.Side == sideParts || k.Side == sideRows {
		p.side = k.Side
	}
	p.at = k.At
	p.syncCursorByID(s)
}
