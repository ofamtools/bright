package queues

import (
	"encoding/json"

	"bright/internal/page"
)

type keptPlace struct {
	Kind string `json:"kind,omitempty"`
	ID   string `json:"id,omitempty"`
}

type keptView struct {
	Open keptPlace `json:"open"`
	At   keptPlace `json:"at"`
	Side int       `json:"side,omitempty"`
}

type kept struct {
	Queue string     `json:"queue,omitempty"`
	Now   keptView   `json:"now"`
	Came  []keptView `json:"came,omitempty"`
}

func viewOf(l left) keptView { return keptView{keptPlace(l.open), keptPlace(l.at), l.side} }

func (p *Page) Keep(page.Snapshot) any {
	k := kept{Queue: p.queueID, Now: viewOf(left{p.open, p.now.on(), p.now.column()})}
	for _, l := range p.came {
		k.Came = append(k.Came, viewOf(l))
	}
	return k
}

// Resume comes before the first read, which leaves an entry or a run that is gone.
func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.queueID, p.open, p.drawn = k.Queue, place(k.Now.Open), ""
	p.now.move(target(k.Now.At), k.Now.Side)
	p.came = nil
	for _, v := range k.Came {
		p.came = append(p.came, left{place(v.Open), target(v.At), v.Side})
	}
}
