package pipelines

import "bright/internal/page"

// lanesAround is the lines above and below the lanes on their own tab: a blank line, the two
// lines of the heading, and one below.
const lanesAround = 4

func (p *Page) laneFacts(s page.Snapshot) page.Facts {
	lanes := p.buildLaneRows(s)
	f := page.Facts{NewKind: "lane", Extra: map[string]string{"focus": "lanes"}}
	f.Cursor = page.Cursor{Size: len(lanes), Chrome: lanesAround, RowHeight: 1, HasViewport: true, InHistory: true}
	if len(lanes) == 0 {
		return f
	}
	f.Cursor.At = at(p.lane, len(lanes))
	f.Cursor.ViewTop, f.Cursor.ViewBottom = p.laneRows.ViewRange(len(lanes))
	f.Focused, f.HasFocused = lanes[f.Cursor.At].lane, true
	if lanes[f.Cursor.At].hasChildren {
		f.Extra["laneHasChildren"] = "true"
	}
	return f
}

// foldLane opens or closes the lane in focus, as h and l do in other trees.
func (p *Page) foldLane(open bool, s page.Snapshot) {
	lanes := p.buildLaneRows(s)
	if len(lanes) == 0 {
		return
	}
	if i := at(p.lane, len(lanes)); lanes[i].hasChildren && lanes[i].expanded != open {
		p.toggleLaneAt(lanes, i)
	}
}

func (p *Page) tabHint() string {
	if p.lanesOnly {
		return ""
	}
	return " · tab steps"
}

func (p *Page) drawLanesOnly(c page.Canvas, s page.Snapshot) {
	r, lanes := c.Area, p.buildLaneRows(s)
	if len(lanes) == 0 {
		text := "No lane is open. An agent makes one when it starts to work, and n makes one too."
		if s.Search() != "" {
			text = "No lane has “" + s.Search() + "” in it."
		}
		c.Screen.DrawTruncated(r.X+3, r.Y+1, r.W-6, text, c.Palette.Muted, c.Palette.Bg, 0)
		return
	}
	p.drawLanesAccordion(c, r.Y+1, max(1, r.H-lanesAround), lanes, s)
}
