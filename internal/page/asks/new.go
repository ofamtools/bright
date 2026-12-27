package asks

import (
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// nextNew goes to the next new decision below the cursor, or from the top again.
func (p *Decisions) nextNew(rows []entry, s page.Snapshot) []page.Effect {
	isNew := func(e entry) bool { return page.NewHere(e.rec, s) }
	if !slices.ContainsFunc(rows, isNew) && p.view != viewOpen {
		p.setView(viewOpen)
		rows = p.load(s)
	}
	at := p.side.at(rows)
	for i := range rows {
		if next := (at + 1 + i) % len(rows); isNew(rows[next]) {
			p.side.choose(next, rows)
			return nil
		}
	}
	return status("No new decision here")
}

// InSight are the decisions on the screen: the rows of the list, and the one beside it.
func (p *Decisions) InSight(s page.Snapshot) []domain.Record {
	rows := p.load(s)
	e, ok := p.side.current(rows)
	if !ok || !p.side.layout().OK {
		return nil
	}
	out := []domain.Record{e.rec}
	if p.side.layout().Single && p.side.reading() {
		return out
	}
	for _, other := range p.side.inView(rows) {
		if other.rec.ID != e.rec.ID {
			out = append(out, other.rec)
		}
	}
	return out
}

// inView are the entries that the list shows.
func (d *side) inView(rows []entry) []entry {
	if len(rows) == 0 {
		return nil
	}
	top, last := d.rows.ViewRange(len(rows))
	return rows[top : last+1]
}

func newColor(pal render.Palette) vt.Color { return pal.SemanticColor("magenta") }

// drawNewSign says beside the views how many decisions are new. A click goes to the next one.
// It returns the column where the header ends.
func (p *Decisions) drawNewSign(c page.Canvas, x int, s page.Snapshot) int {
	n := 0
	for rec := range page.Asks(s) {
		if page.NewHere(rec, s) {
			n++
		}
	}
	if n == 0 {
		return x
	}
	pal, y, from := c.Palette, c.Area.Y+p.side.layout().HeadY, x
	x = c.Screen.DrawText(x, y, c.Area.X+c.Area.W-x, fmt.Sprintf("◆ %d new", n), newColor(pal), pal.Bg, vt.AttrBold)
	x = c.Screen.DrawText(x, y, c.Area.X+c.Area.W-x, " · N next", pal.Muted, pal.Bg, 0)
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: from, Y: y, W: x - from, H: 1}, Scope: "page", Kind: "new"})
	return x
}
