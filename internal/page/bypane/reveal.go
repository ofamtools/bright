package bypane

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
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
	list := p.shown()
	if at := slices.IndexFunc(list, func(ex exchange) bool { return ex.rec.ID == turn }); at >= 0 {
		p.toSide(true)
		p.show(at)
		p.turnID = turn // stay on it, also when it is the newest
	}
}
