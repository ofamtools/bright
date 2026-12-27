package prs

import (
	"encoding/json"

	"bright/internal/page"
)

type kept struct {
	At   int      `json:"at,omitempty"`
	Pull string   `json:"pull,omitempty"`
	Open []string `json:"open,omitempty"`
}

// Names are the opened groups, and OpenOnly opens these.
func (f Folds) Names() []string          { return f.open }
func (f *Folds) OpenOnly(names []string) { f.open = names }

func (p *Page) Keep(s page.Snapshot) any {
	k := kept{At: p.at, Open: p.open.Names()}
	if r, ok := p.focused(s); ok && r.fold == "" {
		k.Pull = r.rec.ID
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if page.ReadKept(raw, &k) {
		p.at, p.opened = max(0, k.At), k.Pull
		p.open.OpenOnly(k.Open)
	}
}
