package bypane

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// revealHere consumes local destinations before the host can open an already
// focused record on Show.
func (p *Page) revealHere(e page.Effect, s page.Snapshot) ([]page.Effect, bool) {
	open, ok := e.(page.Open)
	if !ok {
		return nil, false
	}
	return p.activateHere(domain.Record{Kind: open.Ref.Kind, ID: open.Ref.ID}, s)
}

func (p *Page) activateHere(rec domain.Record, s page.Snapshot) ([]page.Effect, bool) {
	switch rec.Kind {
	case "turn":
		return p.activateTurn(rec, s), true
	case "pane":
		if rec.ID != p.paneID || p.side != sidePanes {
			p.reveal(rec, s)
		}
		if s != nil && s.Flag(domain.ViewAutoReadSetting, true) {
			return page.PaneReadEffects(s, rec.ID), true
		}
	default:
		return nil, false
	}
	return nil, true
}

// Keep the topic open when selecting one of its exchanges. Repeated
// activation of the current exchange also keeps the reading position.
func (p *Page) activateTurn(rec domain.Record, s page.Snapshot) []page.Effect {
	if s != nil && (rec.Props == nil || rec.StringProp("paneId") == "") {
		if full, ok := s.Record(rec.Ref()); ok {
			rec = full
		}
	}
	var eff []page.Effect
	if readEff, ok := page.RecordReadEffect(s, rec); ok {
		eff = []page.Effect{readEff}
	}
	if p.activeStageTab() == tabOverview && !p.drawerZoom {
		if ex, ok := p.reading(); ok && ex.Turn().ID == rec.ID {
			p.side, p.stop = sideContent, stopTalk
			return eff
		}
		if p.stacked() {
			list := p.shown()
			for i, ex := range list {
				if ex.Turn().ID == rec.ID {
					p.side, p.stop = sideContent, stopTalk
					p.story.Show(list, i)
					return eff
				}
			}
		}
	}
	if rec.ID != "" {
		p.reveal(rec, s)
	}
	return eff
}

// reveal chooses a pane, or the pane of a turn, message, or running service with that item in front.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	pane, turn := rec.ID, ""
	switch rec.Kind {
	case "turn":
		pane, turn = rec.StringProp("paneId"), rec.ID
	case "message":
		pane, turn = rec.StringProp("paneId"), rec.StringProp("turnId")
	case "service":
		pane = rec.StringProp("paneId")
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
	if rec.Kind == "service" {
		p.drawerZoom, p.talkZoom = false, false
		if p.nestedOn {
			p.shell.SetTab(tabOverview)
		}
		p.toSide(true)
		p.side, p.stop, p.badge = sideContent, stopBadges, "services"
		return
	}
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
