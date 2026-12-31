package pages

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Keep the shell's motion stride and the drawn grid on the same layout.
func (p *Page) layout() {
	p.panel = 0
	if p.width >= 80 {
		p.panel = max(35, p.width/3)
	}
	p.chrome = 6
	if p.width < 84 {
		p.chrome++
	}
	if p.room < 15 {
		p.chrome -= 2
	}
	cols := max(1, min(3, (p.width-p.panel)/31))
	p.height = 7
	if p.compact || p.room-p.chrome < p.height {
		cols, p.height = 1, 1
	}
	p.columns = cols
	p.top = p.top / cols * cols
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sc, a, pal := c.Screen, c.Area, c.Palette
	if a.W < 8 || a.H < 1 || !p.ready {
		return
	}
	sc.FillRect(a, ' ', pal.Text, pal.Bg, 0)
	x, y, end := a.X, a.Y, a.X+a.W
	titleEnd := sc.DrawTruncated(x, y, a.W, labels.Title, pal.Cyan, pal.Bg, vt.AttrBold)
	if len(p.marked) > 0 {
		sc.DrawTruncated(titleEnd+2, y, end-titleEnd-2, fmt.Sprintf("%d %s", len(p.marked), labels.Marked), pal.Amber, pal.Bg, 0)
	}
	if a.H < 3 {
		return
	}
	pos := max(titleEnd+1, end-17)
	for _, id := range []string{"new", "undo"} {
		pos = sc.DrawBadgeHitZone(pos, y, end, labels.Actions[id], pal.Bg, pal.Emerald, true, "page", "pages.action", id, 0) + 1
	}
	y++
	if a.H >= 15 {
		for i, label := range labels.Metrics {
			box := render.Rect{X: x + i*a.W/6, Y: y, W: (i+1)*a.W/6 - i*a.W/6, H: 2}
			sc.FillRect(box, ' ', pal.Text, pal.Surface, 0)
			sc.DrawTruncated(box.X+1, y, box.W-1, label, pal.TextDim, pal.Surface, 0)
			sc.DrawTruncated(box.X+1, y+1, box.W-1, fmt.Sprint(p.counts[i]), pal.Cyan, pal.Surface, vt.AttrBold)
			sc.AddHit(render.HitZone{Rect: box, Scope: "page", Kind: "pages.facet", Index: i})
		}
		y += 2
	}
	pos = x
	for i, label := range labels.Facets {
		pos = sc.DrawFilterChipHitZone(pos, y, end, label, p.facet == i, pal, "page", "pages.facet", "", i) + 1
	}
	if a.W < 84 {
		if y+1 >= a.Y+a.H {
			return
		}
		y++
		pos = x
	}
	sc.DrawBadgeHitZone(pos, y, end, labels.Sorts[p.sort], pal.Bg, pal.Sky, true, "page", "pages.action", "sort", 0)
	y = a.Y + p.chrome
	if y >= a.Y+a.H {
		return
	}
	selected, ok := p.chosen()
	if !ok {
		sc.DrawTruncated(x, y, a.W, labels.Empty, pal.Muted, pal.Bg, 0)
		return
	}
	w := a.W - p.panel
	now := s.Now()
	for i := p.top; i < min(len(p.rows), p.top+p.capacity()); i++ {
		col, row := (i-p.top)%p.columns, (i-p.top)/p.columns
		rect := render.Rect{X: x + col*w/p.columns, Y: y + row*p.height, W: (col+1)*w/p.columns - col*w/p.columns, H: p.height}
		if rect.Y+rect.H <= a.Y+a.H {
			p.card(c, rect, i, now)
		}
	}
	if p.panel > 0 {
		p.inspector(c, render.Rect{X: x + w, Y: y, W: p.panel, H: a.H - p.chrome}, selected)
	}
}

func (p *Page) card(c page.Canvas, b render.Rect, i int, now time.Time) {
	sc, pal, r := c.Screen, c.Palette, p.rows[i]
	rec := r.rec()
	edge, bg := pal.Border, pal.Surface
	if i == p.at {
		edge, bg = pal.Focus, pal.FocusBg
	}
	sc.AddHit(render.HitZone{Rect: b, Scope: "page", Kind: "pages.card", ID: r.key(), Index: i})
	gutter := "  "
	if rec.BoolProp("starred") {
		gutter = "★ "
	}
	if p.marked[r.key()] {
		gutter = "✓ "
	}
	age := ""
	if !rec.UpdatedAt.IsZero() {
		age = domain.ShortAge(now.Sub(rec.UpdatedAt))
	}
	x, y, end := b.X+1, b.Y+1, b.X+b.W-1
	if b.H == 1 {
		sc.FillRect(b, ' ', pal.Text, bg, 0)
		if i == p.at {
			sc.DrawText(b.X, b.Y, 1, "▎", edge, bg, vt.AttrBold)
		}
		sc.DrawTruncated(x, b.Y, b.W/2, gutter+r.titleText(), pal.Text, bg, vt.AttrBold)
		x += b.W / 2
		y = b.Y
	} else {
		sc.DrawBox(b, edge, bg, true)
		sc.DrawTruncated(x, y, end-x, gutter+r.titleText(), pal.Text, bg, vt.AttrBold)
		sc.DrawTruncated(x, y+2, end-x, strings.Join(strings.Fields(cmp.Or(r.summaryText(), r.bodyText())), " "), pal.TextDim, bg, 0)
		sc.DrawTruncated(x, y+4, end-x-5, r.slugText(), pal.Muted, bg, 0)
		sc.DrawTruncated(end-4, y+4, 4, age, pal.Cyan, bg, 0)
		y++
	}
	pos := sc.DrawBadgeHitZone(x, y, end, r.kindText(), pal.Bg, pal.Sky, true, "page", "pages.badge", "open", i) + 1
	if r.isPinned() {
		pos = sc.DrawBadgeHitZone(pos, y, end, labels.Pinned, pal.Bg, pal.Amber, true, "page", "pages.badge", "pin", i) + 1
	}
	if b.H > 1 {
		pos = x
		y += 2
	}
	if r.isUnread() {
		pos = sc.DrawBadgeHitZone(pos, y, end, labels.New, pal.Bg, pal.Emerald, true, "page", "pages.badge", "open", i) + 1
	}
	if r.isHidden() {
		sc.DrawBadgeHitZone(pos, y, end, labels.Facets[5], pal.Bg, pal.TextDim, true, "page", "pages.badge", "hide", i)
	}
}

func (p *Page) inspector(c page.Canvas, b render.Rect, r item) {
	sc, pal := c.Screen, c.Palette
	rec := r.rec()
	if b.H < 3 {
		return
	}
	sc.DrawBox(b, pal.Border, pal.Surface, true)
	x, y, end, bottom := b.X+1, b.Y+1, b.X+b.W-1, b.Y+b.H-1
	line := func(text string, color vt.Color) {
		if y < bottom {
			sc.DrawTruncated(x, y, end-x, text, color, pal.Surface, 0)
			y++
		}
	}
	line(r.titleText(), pal.Cyan)
	ids := []string{"open", "pin", "hide", "edit", "mark"}
	if r.custom() {
		ids = append(ids, "duplicate")
	}
	for i, id := range ids {
		if y >= bottom {
			return
		}
		key := id
		switch {
		case id == "pin" && r.isPinned():
			key = "unpin"
		case id == "hide" && r.isHidden():
			key = "show"
		case id == "mark" && p.marked[r.key()]:
			key = "unmark"
		}
		col := i % 3
		limit := x + (col+1)*(end-x)/3
		if i == len(ids)-1 {
			limit = end
		}
		sc.DrawBadgeHitZone(x+col*(end-x)/3, y, limit, labels.Actions[key], pal.Bg, pal.Cyan, true, "page", "pages.action", id, 0)
		if col == 2 || i == len(ids)-1 {
			y++
		}
	}
	meta := func(k, v string) { line(fmt.Sprintf("%-9s %s", k, v), pal.TextDim) }
	meta(labels.Kind, cmp.Or(rec.StringProp("pageKind"), r.kindText()))
	meta(labels.Slug, r.slugText())
	if !rec.CreatedAt.IsZero() {
		meta(labels.Created, rec.CreatedAt.Local().Format("2006-01-02 15:04"))
	}
	if !rec.UpdatedAt.IsZero() {
		meta(labels.Updated, rec.UpdatedAt.Local().Format("2006-01-02 15:04"))
	}
	if r.custom() {
		for _, key := range []string{"author", "source", "status", "url"} {
			if v := rec.StringProp(key); v != "" {
				meta(key, v)
			}
		}
	}
	for _, text := range render.Wrap(r.summaryText(), end-x) {
		line(text, pal.Text)
	}
	if r.bodyText() != "" && y < bottom {
		line(labels.Preview, pal.Emerald)
		for _, text := range render.Wrap(r.bodyText(), end-x) {
			line(text, pal.TextDim)
			if y >= bottom {
				break
			}
		}
	}
}
