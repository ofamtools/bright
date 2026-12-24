package show

import (
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

const (
	minW, minH = 24, 10
	maxContent = 104
)

// column is the content column of an area that starts at x and is w wide.
func column(x, w int) (padX, contentW int) {
	if w-8 > maxContent {
		return x + (w-maxContent)/2, maxContent
	}
	return x + 4, w - 8
}

// Draw paints the breadcrumb and the scroll badge, which are the page's own. Everything
// under them is the bound view, which reads no data to draw.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < minW || r.H < minH {
		return
	}
	g, b, crumb := p.current(s)
	padX, contentW := column(r.X, r.W)
	c.Screen.DrawTruncated(padX, r.Y+1, contentW, crumb, pal.Muted, pal.Bg, vt.AttrItalic)

	dots, opts := s.Dots(g.Root)
	f := view.Frame{
		Screen: c.Screen, Area: render.Rect{X: padX, Y: r.Y + 2, W: contentW, H: r.H - 3}, Palette: pal,
		Cursor: p.cursor.At(b.Len()), Live: c.Live, Inset: c.Inset, Dots: dots, DotOptions: opts,
	}
	if dot, ok := s.FocusedDot(); ok {
		f.FocusedDot = &dot
	}
	y := r.Y + 2 + b.HeadHeight(contentW, view.DotRows(dots, opts))
	rootInset := c.Inset.Height(g.Root.Ref(), contentW, r.Y+r.H-y-6)
	y += rootInset + 1
	if b.Len() == 0 {
		b.Draw(f)
		if g.Root.ID == "" {
			c.Screen.DrawText(padX, y, contentW, "Record not found — press backspace to go back.", pal.Muted, pal.Bg, vt.AttrItalic)
		}
		return
	}
	f.Top = p.top(c, b, contentW, max(1, r.Y+r.H-2-y), rootInset, f.Cursor)
	drawn := b.Draw(f)
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+1, f.Top, drawn, b.Len(), pal, pal.Bg)
}

// top is the first spot in view. An inset under the head or under the cursor takes room
// that the page did not know of when it settled, so the scroll is worked out again.
func (p *Page) top(c page.Canvas, b view.Bound, contentW, avail, rootInset, at int) int {
	scroll := p.cursor
	rowInset := c.Inset.Height(b.Below(at), contentW, avail-3)
	if rootInset > 0 || rowInset > 0 {
		scroll.ScrollHeights(b.Len(), avail, func(row int, first bool) int {
			h := b.SpotHeight(row, first, contentW)
			if row == at {
				h += rowInset
			}
			return h
		})
	}
	return scroll.Top()
}
