package bypane

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
)

// sight is all that the right side is made of, besides the time. While it is the same, what was worked out
// from it still holds, so a frame in which nothing happened works out nothing.
type sight struct {
	load, w, h, artIdx, accordionRev, headSub                                              int
	pane, side, stop, badge, doc, topic, chip, row, more, counted                          string
	stageTab                                                                               string
	mine, drawer, zoom, allowed, nested, hideRail, talkZoom, convoZoomAllowed, accordionOn bool
	read, story                                                                            talk.Kept
	pal                                                                                    render.Palette
}

// seen is a number that changes with the sight.
func (p *Page) seen() int {
	now := sight{
		p.reloadSeq, p.lastW, p.lastH, p.shell.ArtIdx(), p.accordionRev, p.headSub, p.paneID, p.side, p.stop, p.badge, p.doc, p.topic, p.chip, p.row, p.more, p.counted,
		p.shell.Tab(), p.mine, p.drawerOpen, p.drawerZoom, p.drawerAllowed, p.nestedOn, p.hideRail, p.talkZoom, p.convoZoomAllowed, p.accordionActive(), p.read.Keep(), p.story.Keep(), p.pal,
	}
	if now != p.sight {
		p.sight = now
		p.sights++
	}
	return p.sights
}

func (p *Page) layout() layout {
	if at := p.seen(); at != p.placedAt {
		lay := p.arrange()
		p.placed, p.placedAt = func() layout { return lay }, at
	}
	return p.placed()
}

// shown is the exchanges to read: those about the open topic.
func (p *Page) shown() []talk.Exchange {
	if at := p.seen(); at != p.listAt {
		p.list, p.listAt = p.det.about().Only(p.mineOnly(), p.topic), at
		if p.topic == noTopic {
			p.list = p.det.about().Without(p.mineOnly())
		}
	}
	return p.list
}

// bodyIn lays out an exchange in w columns.
func (p *Page) bodyIn(w int) func(talk.Exchange) []talk.Line {
	return func(ex talk.Exchange) []talk.Line {
		if p.accordionActive() {
			if chain := p.chainFor(ex); len(chain) > 1 {
				return talk.AccordionBody(chain, p.accordionExpanded, p.look(), w, p.pal)
			}
		}
		return p.laid.Body(ex, p.look(), p.reloadSeq, w, p.pal)
	}
}

const dotsFrom = 10 // columns of a title that its dots leave free

type dotPlace struct {
	of domain.Ref
	w  int
}

// dotRoom is what the dots of a record take at the end of a title of w columns.
func (p *Page) dotRoom(rec domain.Record, w int, s page.Snapshot) int {
	at := dotPlace{rec.Ref(), w}
	if _, known := p.dotRooms[at]; !known {
		p.dotRooms[at] = max(0, w-page.DrawRightDots(p.ruler, dotsFrom, w, -1, rec, 0, render.Palette{}, s))
	}
	return p.dotRooms[at]
}

func (p *Page) drawDots(at declarative.Place, rec domain.Record) {
	if p.dotRoom(rec, at.Rect.W, at.Snapshot) > 0 {
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+dotsFrom, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
	}
}
