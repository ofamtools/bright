package bypane

import (
	"encoding/json"

	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/talk"
)

type kept struct {
	Pane  string    `json:"pane"`
	Row   list.Kept `json:"row"`
	Side  string    `json:"side"`
	Stop  string    `json:"stop,omitempty"` // on the right side
	Badge string    `json:"badge,omitempty"`
	Read  talk.Kept `json:"read"`
	Topic string    `json:"topic,omitempty"`
	Story talk.Kept `json:"story"`
	Chip  string    `json:"chip,omitempty"`
	Focus string    `json:"focus,omitempty"`
	More  string    `json:"more,omitempty"`
	Mine  bool      `json:"mine,omitempty"`

	Drawer     bool   `json:"drawer,omitempty"` // the terminal at the bottom
	DrawerZoom bool   `json:"drawerZoom,omitempty"`
	Before     string `json:"before,omitempty"` // the side that had the focus before the terminal
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{
		Pane: p.paneID, Row: p.panes.Keep(0, nil), Side: p.side, Badge: p.badge,
		Read: p.read.Keep(), Topic: p.topic, Story: p.story.Keep(), Chip: p.chip, Focus: p.row, More: p.more, Mine: p.mine,
		Drawer: p.drawerOpen, DrawerZoom: p.drawerZoom, Before: p.prevSide,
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
	p.mine = k.Mine
	p.panes.Return(k.Row, 0, nil)
	p.paneID = k.Pane
	p.refresh(s)
	if p.paneID != k.Pane || !p.det.known() {
		return // the pane is gone: its neighbour is chosen
	}
	if k.Side == sideContent {
		p.side, p.stop = sideContent, k.Stop
	}
	if k.Drawer && p.drawerAllowed {
		p.drawerOpen, p.drawerZoom, p.prevSide = true, k.DrawerZoom, k.Before
		if k.Side == sideTerminal {
			p.side = sideTerminal
		}
	}
	p.badge, p.topic, p.chip, p.row, p.more = k.Badge, k.Topic, k.Chip, k.Focus, k.More
	p.read.Return(k.Read)
	p.story.Return(k.Story)
	p.settle()
}
