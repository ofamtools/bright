package bypane

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// reveal chooses a pane, or the pane of a turn or a message with that exchange in front.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	pane, turn := rec.ID, ""
	switch rec.Kind {
	case "turn":
		pane, turn = rec.StringProp("paneId"), rec.ID
	case "message":
		pane, turn = rec.StringProp("paneId"), rec.StringProp("turnId")
	}
	p.refresh(s, true) // A newly opened exchange must be available before the next background sort.
	if p.nestedOn {
		nav := p.navList(s)
		if !p.shell.SelectPane(pane, nav) {
			return
		}
		p.applySelected(nav, s)
	} else if i := p.data.rowOf(pane); i >= 0 {
		p.choose(i, s)
	} else {
		return
	}
	p.side, p.message = sidePanes, ""
	if rec.Kind == "message" {
		p.message = rec.ID
	}
	p.topic = ""
	if turn == "" {
		return
	}
	for _, ex := range p.det.said() {
		if ex.Turn().ID != turn {
			continue
		}
		if ex.From() != "" {
			p.mine = false
		}
		p.drawerZoom = false
		if p.nestedOn {
			p.shell.SetTab(tabOverview)
		}
		p.toSide(true)
		p.read.Stay(turn)
		return
	}
}
