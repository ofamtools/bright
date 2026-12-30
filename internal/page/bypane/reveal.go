package bypane

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// revealHere consumes local destinations before the host can open an already
// focused record on Show. Rows and badges supply records, pickers supply refs.
func (p *Page) revealHere(e page.Effect, s page.Snapshot) bool {
	switch e := e.(type) {
	case page.Follow:
		return p.activateHere(e.Record, s)
	case page.Open:
		return p.activateHere(domain.Record{Kind: e.Ref.Kind, ID: e.Ref.ID}, s)
	}
	return false
}

func (p *Page) activateHere(rec domain.Record, s page.Snapshot) bool {
	switch rec.Kind {
	case "turn":
		p.activateTurn(rec, s)
	case "pane":
		if rec.ID != p.paneID || p.side != sidePanes {
			p.reveal(rec, s)
		}
	default:
		return false
	}
	return true
}

// Keep the topic open when selecting one of its exchanges. Repeated
// activation of the current exchange also keeps the reading position.
func (p *Page) activateTurn(rec domain.Record, s page.Snapshot) {
	if p.activeStageTab() == tabOverview && !p.drawerZoom {
		if ex, ok := p.reading(); ok && ex.Turn().ID == rec.ID {
			p.side, p.stop = sideContent, stopTalk
			return
		}
		if p.stacked() {
			list := p.shown()
			for i, ex := range list {
				if ex.Turn().ID == rec.ID {
					p.side, p.stop = sideContent, stopTalk
					p.story.Show(list, i)
					return
				}
			}
		}
	}
	if rec.StringProp("paneId") == "" {
		rec, _ = s.Record(rec.Ref())
	}
	if rec.ID != "" {
		p.reveal(rec, s)
	}
}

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
