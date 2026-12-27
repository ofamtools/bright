package activity

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

const (
	minW = 32
	minH = 10

	listTop    = 6 // title + subtitle + filter chips + spacer + column header
	listBottom = 1 // bottom breathing room
	listChrome = listTop + listBottom

	splitMinContentW = 92
)

func fits(w, h int) bool { return w >= minW && h >= minH }

func listAvail(h int) int { return max(1, h-listTop-listBottom) }

func splitLayout(r render.Rect) (listRect, previewRect render.Rect, hasPreview bool) {
	padX := r.X + 3
	contentW := r.W - 6
	bodyY := r.Y + listTop - 1
	bodyH := max(1, r.H-listTop)
	if contentW < splitMinContentW {
		return render.Rect{X: padX, Y: bodyY, W: contentW, H: bodyH}, render.Rect{}, false
	}
	previewW := max(34, min(52, contentW*38/100))
	listW := contentW - previewW - 3
	return render.Rect{X: padX, Y: bodyY, W: listW, H: bodyH},
		render.Rect{X: padX + listW + 3, Y: bodyY, W: previewW, H: bodyH},
		true
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.wake = time.Time{}
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6

	if !enabled(s) {
		p.drawDisabled(c, padX, r.Y+1, contentW)
		return
	}

	tl := p.timeline(s)
	p.drawHeader(c, padX, r.Y+1, contentW, tl)

	listRect, previewRect, hasPreview := splitLayout(r)
	c.Screen.AddHit(render.HitZone{Rect: listRect, Scope: "page", Kind: "region", ID: "list"})
	if hasPreview {
		c.Screen.AddHit(render.HitZone{Rect: previewRect, Scope: "page", Kind: "region", ID: "preview"})
		c.Screen.DrawVLine(listRect.X+listRect.W+1, listRect.Y, listRect.H, pal.Border, pal.Bg)
	}

	if len(tl.entries) == 0 {
		p.drawEmpty(c, listRect)
		if hasPreview {
			p.drawEmptyPreview(c, previewRect)
		}
		return
	}

	view := p.rows
	if p.lastH == 0 {
		view.Settle(len(tl.entries), listAvail(r.H))
	}
	cur := view.At(len(tl.entries))
	start := view.Top()
	rendered := p.drawRows(c, listRect, tl.entries, cur, start, s)
	for _, e := range tl.entries[start : start+rendered] {
		if e.rec.Kind == "run" && s.Run(e.rec).Ticking {
			p.wake = s.Now().Add(time.Second)
			break
		}
	}
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(tl.entries), pal, pal.Bg)

	if hasPreview {
		p.drawPreview(c, previewRect, tl.entries[cur], s)
	}
}

func (p *Page) drawDisabled(c page.Canvas, x, y, w int) {
	pal := c.Palette
	c.Screen.DrawText(x, y, w, "Activity & Background History", pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawHLine(x, y+1, w, pal.Border, pal.Bg)
	c.Screen.DrawTruncated(x, y+3, w, "Activity page is disabled by setting:ui.activity_page (false).", pal.Amber, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(x, y+4, w, "Press enter to open setting:ui.activity_page and re-enable it, or switch pages with [ and ].", pal.Muted, pal.Bg, vt.AttrItalic)
}

func (p *Page) drawHeader(c page.Canvas, x, y, w int, tl timeline) {
	pal := c.Palette
	tx := c.Screen.DrawText(x, y, w, "Activity & Background History", pal.Text, pal.Bg, vt.AttrBold)
	summary := fmt.Sprintf("  %d events", tl.counts[catAll])
	if tl.running > 0 {
		summary += fmt.Sprintf(" · %d active", tl.running)
	}
	if tl.failed > 0 {
		summary += fmt.Sprintf(" · %d failed", tl.failed)
	}
	if tx < x+w-16 {
		c.Screen.DrawTruncated(tx, y, max(0, x+w-tx-16), summary, pal.Muted, pal.Bg, 0)
	}

	hx := x
	if q := strings.TrimSpace(p.searchText()); q != "" {
		hx = c.Screen.DrawBadge(hx, y+1, x+w, fmt.Sprintf("FILTER: %s · esc clear", q), pal.Bg, pal.Amber, true) + 2
	}
	c.Screen.DrawTruncated(hx, y+1, max(0, x+w-hx),
		"f/tab/h/l category · / search · enter show · r refresh/re-run · {/} jump day",
		pal.Muted, pal.Bg, vt.AttrItalic)

	fx := x
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y + 2, W: w, H: 1}, Scope: "page", Kind: "region", ID: "filters"})
	for i := range catCount {
		label := fmt.Sprintf("%s (%d)", i.label(), tl.counts[i])
		startX := fx
		fx = c.Screen.DrawFilterChip(fx, y+2, x+w, label, p.category == i, pal)
		endX := min(x+w, fx-1)
		if endX <= startX {
			endX = min(x+w, fx)
		}
		if endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y + 2, W: endX - startX, H: 1},
				Scope: "page", Kind: "tab", ID: i.key(), Index: int(i),
			})
		}
	}
	c.Screen.DrawHLine(x, y+3, w, pal.Border, pal.Bg)
}

func (p *Page) drawRows(c page.Canvas, r render.Rect, entries []entry, cur, start int, s page.Snapshot) int {
	pal := c.Palette
	y := r.Y
	now := s.Now()

	// Column header bar
	c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	timeX := r.X + render.StarGutterWidth
	timeW := 8
	statusX := timeX + timeW + 1
	statusW := 12
	eventX := statusX + statusW + 1
	c.Screen.DrawText(timeX, y, timeW, "TIME", pal.Blue, pal.Surface, vt.AttrBold)
	c.Screen.DrawText(statusX, y, statusW, "STATUS", pal.Blue, pal.Surface, vt.AttrBold)
	c.Screen.DrawText(eventX, y, max(6, r.X+r.W-eventX), "EVENT", pal.Blue, pal.Surface, vt.AttrBold)
	y++

	avail := max(1, r.H-1)
	rendered := 0
	for i := start; i < len(entries) && rendered < avail; i++ {
		e := entries[i]
		rendered++
		selected := c.Live && i == cur
		bg := pal.Bg
		if i%2 == 1 {
			bg = pal.Surface
		}
		if selected {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
		if selected {
			c.Screen.SetCell(r.X-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		starred := s.Starred(e.rec)
		c.Screen.DrawStarGutter(r.X, y, starred, bg, pal)
		c.Screen.DrawTruncated(timeX, y, timeW, formatRelative(e.at, now), pal.Muted, bg, 0)

		stCol := pal.SemanticColor(e.statusColor)
		stText := statusGlyph(e.status) + " " + e.status
		c.Screen.DrawTruncated(statusX, y, statusW, stText, stCol, bg, vt.AttrBold)

		icon, colName := s.Style(e.rec.Kind)
		icon = cmp.Or(icon, "◆")
		c.Screen.DrawText(eventX, y, 2, icon, pal.SemanticColor(colName), bg, vt.AttrBold)

		titleX := eventX + 2
		rowEnd := page.DrawRightDots(c.Screen, titleX+12, r.X+r.W, y, e.rec, bg, pal, s)
		remW := rowEnd - titleX
		if remW > 0 {
			titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
			title := p.titleOf(e.rec, s)
			if e.summary != "" && remW >= 46 {
				titleW := min(max(22, remW*52/100), remW-14)
				c.Screen.DrawTruncated(titleX, y, titleW, title, titleFG, bg, titleAttr)
				sumX := titleX + titleW + 1
				if sumW := rowEnd - sumX; sumW > 3 {
					c.Screen.DrawTruncated(sumX, y, sumW, e.summary, pal.TextDim, bg, 0)
				}
			} else {
				c.Screen.DrawTruncated(titleX, y, remW, title, titleFG, bg, titleAttr)
			}
		}
		c.Screen.MarkRecord(e.rec, render.Rect{X: r.X, Y: y, W: r.W, H: 1})
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X - 1, Y: y, W: r.W + 1, H: 1},
			Scope: "page", Kind: "row", ID: e.rec.ID, Index: i,
		})
		y++
	}
	return rendered
}

func (p *Page) drawEmpty(c page.Canvas, r render.Rect) {
	pal := c.Palette
	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	c.Screen.DrawText(r.X+render.StarGutterWidth, r.Y, max(6, r.W-render.StarGutterWidth), "ACTIVITY TIMELINE", pal.Blue, pal.Surface, vt.AttrBold)

	q := strings.TrimSpace(p.searchText())
	var msg string
	switch {
	case q != "":
		msg = fmt.Sprintf("No %s activity matches %q — press esc to clear search or f to switch category.", strings.ToLower(p.category.label()), q)
	case p.category != catAll:
		msg = fmt.Sprintf("No %s activity yet — press f/tab for All activity or r to refresh.", p.category.label())
	default:
		msg = "No activity recorded yet. Summary reports, runs, turns, and signals appear here newest-first. Press r to refresh."
	}
	lines := render.Wrap(msg, max(16, r.W-4))
	y := r.Y + 2
	for _, line := range lines {
		if y >= r.Y+r.H-1 {
			break
		}
		c.Screen.DrawTruncated(r.X+2, y, max(8, r.W-4), line, pal.Muted, pal.Bg, vt.AttrItalic)
		y++
	}
}

func (p *Page) drawEmptyPreview(c page.Canvas, r render.Rect) {
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	c.Screen.DrawText(r.X+2, r.Y+1, max(8, r.W-4), "EVENT DETAILS", pal.Blue, pal.Surface, vt.AttrBold)
	c.Screen.DrawHLine(r.X+2, r.Y+2, max(4, r.W-4), pal.Border, pal.Surface)
	c.Screen.DrawTruncated(r.X+2, r.Y+4, max(8, r.W-4), "Select an activity item to inspect metadata and payload.", pal.Muted, pal.Surface, vt.AttrItalic)
}

func (p *Page) drawPreview(c page.Canvas, r render.Rect, e entry, s page.Snapshot) {
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	if r.W < 16 || r.H < 6 {
		return
	}

	px := r.X + 2
	pw := r.W - 4
	y := r.Y + 1
	bottom := r.Y + r.H - 2

	// Header: kind icon + kind name + status badge
	icon, colName := s.Style(e.rec.Kind)
	icon = cmp.Or(icon, "◆")
	hx := c.Screen.DrawText(px, y, 2, icon, pal.SemanticColor(colName), pal.Surface, vt.AttrBold)
	hx = c.Screen.DrawText(hx+1, y, max(4, pw-16), strings.ToUpper(strings.ReplaceAll(e.rec.Kind, "_", " ")), pal.SemanticColor(colName), pal.Surface, vt.AttrBold) + 1
	c.Screen.DrawBadge(hx, y, px+pw, e.status, pal.Bg, pal.SemanticColor(e.statusColor), true)
	y++

	// Title (wrapped, max 2 lines)
	titleFG, titleAttr := render.StarredText(s.Starred(e.rec), pal.Text, vt.AttrBold, pal)
	titleLines := render.Wrap(p.titleOf(e.rec, s), pw)
	for i, line := range titleLines {
		if i >= 2 || y >= bottom {
			break
		}
		c.Screen.DrawTruncated(px, y, pw, line, titleFG, pal.Surface, titleAttr)
		y++
	}
	if y < bottom {
		if n := page.DrawDetailDots(c.Screen, px, y, pw, e.rec, pal.Surface, pal, s); n > 0 {
			y += n
		}
	}
	y++

	// Metadata rows
	labelW := 10
	valW := max(8, pw-labelW)
	for _, row := range entryMeta(e, s) {
		if y >= bottom-2 {
			break
		}
		c.Screen.DrawText(px, y, labelW-1, row.label, pal.Muted, pal.Surface, vt.AttrBold)
		fg := pal.TextDim
		var attr vt.Attr
		if row.color != "" {
			fg = pal.SemanticColor(row.color)
			attr = vt.AttrBold
		}
		c.Screen.DrawTruncated(px+labelW, y, valW, row.value, fg, pal.Surface, attr)
		y++
	}

	// Payload preview
	if y+2 < bottom {
		y++
		c.Screen.DrawHLine(px, y, pw, pal.Border, pal.Surface)
		c.Screen.DrawTruncated(px+1, y, max(4, pw-2), " PREVIEW ", pal.Blue, pal.Surface, vt.AttrBold)
		y++
		pills := refpill.For(s)
		lines := view.Rich(s, pills, entryPreviewText(e, s), pw)
		avail := bottom - y
		for i := 0; i < avail && i < len(lines); i++ {
			more := ""
			if i == avail-1 && len(lines) > avail {
				more = fmt.Sprintf(" (+%d more)", len(lines)-avail)
			}
			at := lines[i].Draw(c.Screen, px, y+i, pw-len(more), pills, refpill.Look{FG: pal.TextDim, BG: pal.Surface, Cut: true}, pal)
			c.Screen.DrawText(at, y+i, px+pw-at, more, pal.Muted, pal.Surface, 0)
		}
	}

	// Footer hint
	c.Screen.DrawTruncated(px, r.Y+r.H-1, pw, "enter open show · r refresh/re-run", pal.Muted, pal.Surface, vt.AttrItalic)
}

// titleOf is the title of a row. A report is titled by the newest turn that it is about, as
// that turn's view says it (turn.title); the turn is looked up once per report.
func (p *Page) titleOf(rec domain.Record, s page.Snapshot) string {
	if rec.Kind != "summary_report" {
		return rec.Title()
	}
	turn, about := p.reports.Newest(s.Epoch(), rec, s.Records("turn"))
	return view.ReportTitle(s, rec, turn, about, "activity", nil)
}
