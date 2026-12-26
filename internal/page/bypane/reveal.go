package bypane

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/talk"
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
	p.refresh(s)
	i := slices.IndexFunc(p.data.panes(), func(r paneRow) bool { return r.rec.ID == pane })
	if i < 0 {
		return
	}
	p.choose(i, s)
	p.side, p.message = sidePanes, ""
	if rec.Kind == "message" {
		p.message = rec.ID
	}
	p.topic = ""
	if slices.ContainsFunc(p.shown(), func(ex talk.Exchange) bool { return ex.Turn().ID == turn }) {
		p.toSide(true)
		p.read.Stay(turn)
	}
}
