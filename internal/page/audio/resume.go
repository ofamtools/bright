package audio

import (
	"slices"

	"bright/internal/page"
)

type keptAudio struct {
	Part string    `json:"part,omitempty"`
	Side string    `json:"side,omitempty"`
	At   [4]string `json:"at,omitempty"`
}

// Keep persists the active Audio section and selection across hot upgrades (g U).
func (p *Page) Keep() any {
	return keptAudio{
		Part: parts[p.part],
		Side: p.side,
		At:   p.at,
	}
}

// Resume restores the Audio page section and selection after an upgrade.
func (p *Page) Resume(raw []byte, s page.Snapshot) {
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
