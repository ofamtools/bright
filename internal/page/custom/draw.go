package custom

import (
	"cmp"
	"strings"

	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	screen, r, pal := c.Screen, c.Area, c.Palette
	screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	rec, ok := p.open(s)
	if !ok {
		screen.DrawText(r.X+2, r.Y+2, max(10, r.W-4), "No custom page selected · press g v to pick or create one.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	x := r.X + 2
	w := textWidth(r.W)

	// Header strip
	screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 2}, ' ', pal.Text, pal.Surface, 0)
	hx := screen.DrawBadge(x, r.Y, r.X+r.W-2, "▤ PAGE", pal.Bg, pal.Accent, true) + 1
	kind := cmp.Or(rec.StringProp("pageKind"), "markdown")
	hx = screen.DrawBadge(hx, r.Y, r.X+r.W-2, kind, pal.Bg, pal.Cyan, false) + 1
	if rec.BoolProp("pinned") {
		hx = screen.DrawBadge(hx, r.Y, r.X+r.W-2, "📌 PINNED", pal.Bg, pal.Amber, true) + 1
	}
	keys := takesKeys(s)
	if done, total := ticked(checksOf(rec)); keys && total > 0 {
		hx = drawPart(screen, hx, r.Y, r.X+r.W-2, countBadge(done, total, pal)) + 1
	}
	screen.DrawTruncated(hx, r.Y, max(8, r.X+r.W-hx-2), rec.Title(), pal.Text, pal.Surface, vt.AttrBold)

	var meta []string
	if slug := rec.StringProp("slug"); slug != "" {
		meta = append(meta, slug)
	}
	if tid := rec.StringProp("taskId"); tid != "" {
		meta = append(meta, "◆ "+s.TaskTitle(tid))
	}
	if sum := strings.TrimSpace(rec.StringProp("summary")); sum != "" {
		meta = append(meta, sum)
	}
	metaEnd := page.DrawRightDots(screen, x+12, x+w, r.Y+1, rec, pal.Surface, pal, s)
	screen.DrawTruncated(x, r.Y+1, max(6, metaEnd-x), strings.Join(meta, " · "), pal.Muted, pal.Surface, 0)

	bodyY := r.Y + 3
	footerY := r.Y + r.H - 1
	viewH := textHeight(r.H)

	rail, stage := p.rail.Split(render.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: r.H - 3})
	textW := textWidth(stage.W)
	lines := p.lines(rec, textW, pal, s)
	at := p.scroll.At(len(lines))
	top := p.scroll.At(scrollStops(len(lines), viewH))
	if keys {
		top = min(p.scroll.Top(), scrollStops(len(lines), viewH)-1)
	}

	if starts := navLines(lines); len(starts) > 0 {
		p.rail.Draw(screen, rail, navItems(lines), partAt(starts, at), c.Live, pal)
	}
	rendered := 0
	for i := 0; i < viewH && top+i < len(lines); i++ {
		rendered++
		drawLine(screen, stage.X, bodyY+i, textW, lines[top+i], keys && top+i == at && !p.rail.Focused(), pal)
	}
	screen.DrawScrollBadge(r.X+r.W-2, r.Y, top, rendered, len(lines), pal, pal.Surface)

	// Footer strip
	foot := "j/k/ctrl+u/d scroll · gg/G top/bottom · e edit · g r relate · g v pages · ctrl+o back"
	if keys && len(lines) > 0 {
		foot = hint(lines[at]) + " · J/K next place · e edit · g v pages · ctrl+o back"
	}
	if p.rail.Focused() {
		foot = "j/k section · enter or l goes in · e edit · g v pages · ctrl+o back"
	} else if p.rail.Shown() {
		foot = "esc sections · " + foot
	}
	screen.FillRect(render.Rect{X: r.X, Y: footerY, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	screen.DrawTruncated(x, footerY, w, foot, pal.Muted, pal.Surface, 0)
}

// drawLine draws one line of a page. left is the column of the mark of the cursor, and the text
// begins two further.
func drawLine(screen *render.Screen, left, y, w int, l line, cursor bool, pal render.Palette) {
	x := left + 2
	if cursor {
		screen.DrawText(left, y, 2, "▎", pal.Focus, pal.Bg, vt.AttrBold)
	}
	if l.rule {
		screen.DrawHLine(x, y, w, l.fg, l.bg)
		return
	}
	bg, attrs := l.bg, l.attrs
	if cursor && l.act.kind != actNone {
		bg, attrs = pal.SurfaceHi, attrs|vt.AttrBold
	}
	if bg != pal.Bg {
		screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', l.fg, bg, 0)
	}
	end := x
	if l.rich != nil {
		end = screen.DrawTruncated(x, y, w, l.lead, l.fg, bg, attrs)
		end = l.rich.Draw(screen, end, y, x+w-end, refpill.Set{}, refpill.Look{FG: l.fg, BG: bg, Attrs: attrs}, pal)
	} else {
		end = screen.DrawTruncated(x, y, w, l.text, l.fg, bg, attrs)
	}
	for _, part := range l.badges {
		end = drawPart(screen, end+1, y, x+w, part)
	}
	if l.after != "" {
		screen.DrawTruncated(end+2, y, x+w-end-2, l.after, pal.Muted, bg, 0)
	}
}

func drawPart(screen *render.Screen, x, y, maxX int, b badge) int {
	return screen.DrawBadge(x, y, maxX, b.text, b.fg, b.bg, b.bold)
}
