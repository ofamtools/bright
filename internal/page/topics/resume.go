package topics

import (
	"encoding/json"

	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/talk"
)

type kept struct {
	Topic  string    `json:"topic"`
	Row    list.Kept `json:"row"`
	Search string    `json:"search,omitempty"`
	Side   string    `json:"side"`
	Stop   string    `json:"stop,omitempty"` // on the right side
	Badge  string    `json:"badge,omitempty"`
	Read   talk.Kept `json:"read"`
	Mine   bool      `json:"mine,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{
		Topic: p.topicID, Row: p.rows.Keep(0, nil), Search: p.search.Text(), Side: p.side,
		Badge: p.badge, Read: p.read.Keep(), Mine: p.mine,
	}
	if p.side == sideContent {
		k.Stop = p.stop
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.mine, p.topicID = k.Mine, k.Topic
	p.rows.Return(k.Row, 0, nil)
	p.refresh(s, true)
	if p.topicID != k.Topic || k.Topic == "" {
		return // the topic is gone: its neighbour is chosen
	}
	if k.Side == sideContent {
		p.side, p.stop = sideContent, k.Stop
	}
	p.badge = k.Badge
	p.read.Return(k.Read)
	p.settle()
}
