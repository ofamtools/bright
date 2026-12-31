package agenttasks

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agenttasks/nested"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const (
	cardHeight = 5
	wideEnough = 90  // for the detail beside the list
	twoColumns = 104 // for the prompts beside the updates
)

// areas are where things stand, from the top left of the page. A narrow page has either the list
// or the detail.
type areas struct {
	tiles, chips int
	list, detail render.Rect
}

func (p *Page) places() areas {
	a := areas{tiles: -1, chips: 1}
	if p.h >= 26 && p.w >= 60 {
		a.tiles, a.chips = 0, 3
	}
	top := a.chips + 2
	body := render.Rect{X: 1, Y: top, W: max(0, p.w-2), H: max(0, p.h-top)}
	a.list, a.detail = body, render.Rect{}
	if p.w >= wideEnough {
		a.list.W = max(40, min(body.W*2/5, 64))
		a.detail = render.Rect{X: a.list.X + a.list.W + 1, Y: top, W: body.W - a.list.W - 1, H: body.H}
	} else if p.side != sideList {
		a.list, a.detail = render.Rect{}, body
	}
	return a
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.w, p.h = c.Area.W, c.Area.H
	sc, pal := c.Screen, c.Palette
	sc.FillRect(c.Area, ' ', pal.Text, pal.Bg, 0)
	if p.w < 30 || p.h < 12 {
		sc.DrawTruncated(c.Area.X+1, c.Area.Y, p.w-2, "Agent tasks needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	t, at, ok := p.current(s)
	a := p.places()
	at0 := func(r render.Rect) render.Rect { r.X, r.Y = r.X+c.Area.X, r.Y+c.Area.Y; return r }
	p.drawFilters(sc, c.Area, a, pal)
	if !ok {
		why := "No agent task yet. They are found in what you ask agents, once an exchange is over."
		if len(p.tasks) > 0 {
			why = "No agent task matches this filter and search."
		}
		x := c.Area.X + 2
		sc.DrawTruncated(x, c.Area.Y+a.list.Y+1, p.w-4, why, pal.Muted, pal.Bg, vt.AttrItalic)
		sc.DrawBadgeHitZone(x, c.Area.Y+a.list.Y+3, x+p.w-4, "+ New", pal.Text, pal.SurfaceHi, false, "page", zoneDo, "create", 0)
		return
	}
	if a.list.W > 0 {
		p.drawList(sc, at0(a.list), at, c.Live, s, pal)
	}
	if a.detail.W > 0 {
		p.drawDetail(sc, at0(a.detail), t, a.list.W, c.Live, s, pal)
	}
}

func (p *Page) drawFilters(sc *render.Screen, area render.Rect, a areas, pal render.Palette) {
	x, end := area.X+1, area.X+area.W-1
	counts := make([]int, len(filters))
	figures := 0
	for i, f := range filters {
		for _, t := range p.tasks {
			if t.in(f.id) {
				counts[i]++
			}
		}
		if f.figure != "" {
			figures++
		}
	}
	if a.tiles >= 0 {
		w := (end - x + 1) / figures
		for i, f := range filters {
			if f.figure == "" {
				continue
			}
			tile := render.Rect{X: x + i*w, Y: area.Y + a.tiles, W: w - 1, H: 3}
			sc.DrawCardBoxHitClipped(tile, area, pal.Border, pal.Surface, "page", zoneFilter, f.id, i)
			sc.DrawTruncated(tile.X+2, tile.Y+1, tile.W-4, fmt.Sprintf("%d %s", counts[i], f.figure), pal.SemanticColor(f.tone), pal.Surface, vt.AttrBold)
		}
	}
	y := area.Y + a.chips
	for i, f := range filters {
		x = sc.DrawFilterChipHitZone(x, y, end, fmt.Sprintf("%s %d", f.label, counts[i]), f.id == p.filter, pal, "page", zoneFilter, f.id, i) + 1
	}
	sc.DrawBadgeHitZone(x+1, y, end, "⇅ "+p.sortBy, pal.Text, pal.SurfaceHi, false, "page", zoneDo, "sort", 0)
}

func (p *Page) drawList(sc *render.Screen, r render.Rect, at int, live bool, s page.Snapshot, pal render.Palette) {
	for i := p.rows.Top(); i < len(p.shown); i++ {
		card := render.Rect{X: r.X, Y: r.Y + (i-p.rows.Top())*cardHeight, W: r.W, H: cardHeight}
		if card.Y+card.H > r.Y+r.H && i > p.rows.Top() {
			break
		}
		p.drawCard(sc, card, r, p.shown[i], i, i == at, live && p.side == sideList, s, pal)
	}
}

// drawCard is one request, in the words of the owner, with what its agent said last.
func (p *Page) drawCard(sc *render.Screen, r, clip render.Rect, t task, i int, chosen, focused bool, s page.Snapshot, pal render.Palette) {
	border, bg := pal.Border, pal.Surface
	if chosen {
		bg = pal.SurfaceHi
		if border = pal.TextDim; focused {
			border = pal.Focus
		}
	}
	sc.DrawCardBoxHitClipped(r, clip, border, bg, "page", zoneCard, t.id(), i)
	x, end, y := r.X+2, r.X+r.W-2, r.Y+1
	sc.DrawStarGutter(x, y, t.star(), bg, pal)
	if t.unread() {
		sc.DrawTruncated(x+2, y, 1, "•", pal.Gold, bg, vt.AttrBold)
	}
	sc.DrawTruncated(x+4, y, end-x-4, domain.FirstLine(t.request()), pal.Text, bg, vt.AttrBold)
	next := nested.DrawStatus(sc, x+4, y+1, end, t.status(), pal) + 1
	next = sc.DrawTruncated(next, y+1, end-next, fmt.Sprintf("%2d %s", len(t.from()), plural(len(t.from()), "prompt")), pal.TextDim, bg, 0)
	if age := domain.AgeSince(t.since(), s.Now()); age != "" && next+1+runewidth.StringWidth(age) <= end {
		sc.DrawTruncated(end-runewidth.StringWidth(age), y+1, runewidth.StringWidth(age), age, pal.Muted, bg, 0)
	}
	next = x + 4
	if id := t.pane(); id != "" {
		name := runewidth.Truncate(s.PaneTitle(id), max(8, (end-next)/2), "…")
		next = sc.DrawBadgeHitZone(next, y+2, end, "▸ "+name, pal.Cyan, pal.Bg, false, "page", zonePane, id, i) + 1
	}
	if mark := s.ProjectMark(t.record()); mark.Assigned && next < end {
		sc.DrawBadge(next, y+2, end, runewidth.Truncate(mark.Title, max(1, end-next-2), "…"), mark.Color, pal.Bg, false)
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// drawDetail has what is nested in a request. The request itself stands in the list, so it is
// written here only where the card cuts it off, or where there is no list beside it.
func (p *Page) drawDetail(sc *render.Screen, r render.Rect, t task, cardW int, live bool, s page.Snapshot, pal render.Palette) {
	y, end := r.Y, r.X+r.W
	if text := t.request(); strings.Contains(text, "\n") || runewidth.StringWidth(text) > cardW-8 {
		lines := render.Wrap(text, r.W-1)
		room := max(1, r.H/4)
		for i, line := range lines[:min(len(lines), room)] {
			if i == room-1 && len(lines) > room {
				line = runewidth.Truncate(line, max(1, r.W-3), "") + " …"
			}
			sc.DrawTruncated(r.X+1, y, r.W-1, line, pal.Text, pal.Bg, vt.AttrBold)
			y++
		}
	}
	x := r.X
	for i, b := range []struct{ do, label string }{
		{"reply", "Reply"}, {"open_pane", "Open pane"}, {"open_turn", "Open turn"},
		{"read", map[bool]string{true: "Mark read", false: "Mark unread"}[t.unread()]},
		{"star", map[bool]string{true: "Unstar", false: "Star"}[t.star()]},
		{"edit", "Edit"}, {"delete", "Delete"}, {"create", "+ New"},
	} {
		fg, bg := pal.Text, pal.SurfaceHi
		if i == 0 {
			fg, bg = pal.Bg, pal.Accent
		}
		x = sc.DrawBadgeHitZone(x, y, end, b.label, fg, bg, i == 0, "page", zoneDo, b.do, i) + 1
	}
	y += 2
	context, updates := render.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}, render.Rect{}
	if r.W >= twoColumns {
		context.W = r.W * 3 / 5
		updates = render.Rect{X: r.X + context.W + 1, Y: y, W: r.W - context.W - 1, H: context.H}
	} else { // the updates take what they need, at most half, so both are always in sight
		h := max(5, min(context.H/2, 4+3*len(t.said())))
		context.H -= h
		updates = render.Rect{X: r.X, Y: y + context.H, W: r.W, H: h}
	}
	style := view.StyleOf(s)
	key := fmt.Sprint(p.stamp, "\n", t.id(), style)
	p.detail[sideContext].Draw(sc, context, "CONTEXT & EVIDENCE", zoneContext, live && p.side == sideContext, key, nested.Context(t.from(), s.PaneTitle, style), pal)
	p.detail[sideUpdates].Draw(sc, updates, "AGENT STATUS UPDATES", zoneUpdates, live && p.side == sideUpdates, key, nested.Updates(t.status(), t.said()), pal)
}
