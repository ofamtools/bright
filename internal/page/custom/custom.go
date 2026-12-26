// Package custom is the Custom page: a Markdown or JSON blocks page written by the owner or
// an agent.
package custom

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"
)

// Page holds which page is open and how far it is scrolled. The cursor of scroll is the
// first visible line.
type Page struct {
	id     string
	found  domain.Ref // the record that enter went to, when a line of the page names it
	scroll list.List
	width  int // of the text, from the last Settle
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return &Page{} }}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rec, ok := p.open(s)
	if !ok {
		return page.Facts{}
	}
	n := max(1, len(pageLines(rec, p.width, render.Palette{}, s)))
	f := page.Facts{Focused: rec, HasFocused: true, Cursor: page.Cursor{At: p.scroll.At(n), Size: n, Chrome: 4, RowHeight: 1}}
	if p.found.ID != "" {
		f.Extra = map[string]string{p.found.Kind: p.found.ID}
	}
	return f
}

// reveal scrolls to the first line that names rec, by its title or its id.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	p.found = domain.Ref{}
	open, ok := p.open(s)
	if !ok {
		return
	}
	lines := pageLines(open, p.width, render.Palette{}, s)
	title := strings.TrimSpace(rec.Title())
	at := slices.IndexFunc(lines, func(l line) bool {
		return strings.Contains(l.text, rec.ID) || title != "" && strings.Contains(l.text, title)
	})
	if at >= 0 {
		p.found = rec.Ref()
		p.scroll.Select(at, len(lines))
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Show:
		p.id, p.found = in.Record.ID, domain.Ref{}
		p.scroll.Reset()
		return []page.Effect{page.Status{Text: "Custom Page · " + in.Record.Title() + " (j/k scroll · e edit · g v switch · ctrl+o back)"}}
	case page.Select:
		p.found = domain.Ref{}
		p.scroll.Select(in.Index, in.Index+1)
	case page.Settle:
		p.width = textWidth(in.W)
		if rec, ok := p.open(s); ok {
			p.scroll.Move(0, scrollStops(len(pageLines(rec, p.width, render.Palette{}, s)), textHeight(in.H)))
		}
	}
	return nil
}

func (p *Page) open(s page.Snapshot) (domain.Record, bool) {
	if p.id == "" {
		return domain.Record{}, false
	}
	return s.Record(domain.Ref{Kind: "page", ID: p.id})
}

func textWidth(w int) int  { return max(16, w-4) }
func textHeight(h int) int { return max(1, h-4) }

// scrollStops counts the lines that can be at the top without leaving blank space below.
func scrollStops(lines, visible int) int { return max(0, lines-visible) + 1 }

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
	screen.DrawTruncated(hx, r.Y, max(8, r.X+r.W-hx-2), rec.Title(), pal.Text, pal.Surface, vt.AttrBold)

	metaParts := []string{rec.ID}
	if tid := rec.StringProp("taskId"); tid != "" {
		metaParts = append(metaParts, "◆ "+s.TaskTitle(tid))
	}
	if sum := strings.TrimSpace(rec.StringProp("summary")); sum != "" {
		metaParts = append(metaParts, sum)
	}
	screen.DrawTruncated(x, r.Y+1, w, strings.Join(metaParts, " · "), pal.Muted, pal.Surface, 0)

	bodyY := r.Y + 3
	footerY := r.Y + r.H - 1
	viewH := textHeight(r.H)

	lines := pageLines(rec, w, pal, s)
	top := p.scroll.At(scrollStops(len(lines), viewH))

	rendered := 0
	for i := 0; i < viewH; i++ {
		idx := top + i
		if idx >= len(lines) {
			break
		}
		rendered++
		ln := lines[idx]
		ry := bodyY + i
		if ln.rule {
			screen.DrawHLine(x, ry, w, ln.fg, ln.bg)
			continue
		}
		if ln.bg != pal.Bg {
			screen.FillRect(render.Rect{X: x, Y: ry, W: w, H: 1}, ' ', ln.fg, ln.bg, 0)
		}
		screen.DrawTruncated(x, ry, w, ln.text, ln.fg, ln.bg, ln.attrs)
	}
	screen.DrawScrollBadge(r.X+r.W-2, r.Y, top, rendered, len(lines), pal, pal.Surface)

	// Footer strip
	screen.FillRect(render.Rect{X: r.X, Y: footerY, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	screen.DrawTruncated(x, footerY, w, "j/k/ctrl+u/d scroll · gg/G top/bottom · e edit · g r relate · g v pages · ctrl+o back", pal.Muted, pal.Surface, 0)
}
