package qareview

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, area := c.Screen, c.Palette, c.Area
	if area.W < 30 || area.H < 10 {
		sc.DrawTruncated(area.X+1, area.Y+1, max(1, area.W-2), "QA Review needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	sc.FillRect(area, ' ', pal.Text, pal.Bg, 0)

	all := p.allActive(s)
	filtered := p.items(s)
	cur, _, _, hasCur := p.current(s)

	total, pending, approved, rejected, changes := len(all), 0, 0, 0, 0
	for _, r := range all {
		switch normalizeStatus(r.StringProp("status")) {
		case domain.QAReviewApproved:
			approved++
		case domain.QAReviewRejected:
			rejected++
		case domain.QAReviewNeedsChanges:
			changes++
		default:
			pending++
		}
	}

	// If unified side nav is off and room allows, draw an internal left nav rail.
	stage := area
	if !page.UnifiedSideNav(s) && area.W >= 88 {
		railW := min(32, max(24, area.W/4))
		rail := render.Rect{X: area.X, Y: area.Y, W: railW, H: area.H}
		p.drawInnerNav(sc, rail, filtered, cur.ID, pal)
		sc.FillRect(render.Rect{X: area.X + railW, Y: area.Y, W: 1, H: area.H}, '│', pal.Border, pal.Bg, 0)
		stage = render.Rect{X: area.X + railW + 1, Y: area.Y, W: area.W - railW - 1, H: area.H}
	}

	x, iw, y := stage.X+2, max(20, stage.W-4), stage.Y+1
	bottom := stage.Y + stage.H - 1

	// Top header + progress bar
	hx := sc.DrawText(x, y, iw, "☑ QA Review", pal.Text, pal.Bg, vt.AttrBold) + 2
	if total > 0 {
		pct := (approved * 100) / total
		prog := fmt.Sprintf(" %d/%d approved (%d%%) ", approved, total, pct)
		hx = sc.DrawBadge(hx, y, x+iw, prog, pal.Bg, pal.Emerald, true) + 1
	}
	if q := strings.TrimSpace(s.Search()); q != "" {
		sc.DrawBadge(hx, y, x+iw, " / "+q+" ", pal.Bg, pal.Sky, true)
	}
	y += 2

	// 4 bordered metric tiles when vertical room permits
	if bottom-y >= 16 && iw >= 48 {
		p.drawMetricTiles(sc, render.Rect{X: x, Y: y, W: iw, H: 3}, total, pending, approved, rejected+changes, pal)
		y += 4
	}

	// Clickable status filter chips
	p.drawFilterChips(sc, x, y, iw, total, pending, approved, rejected, changes, pal)
	y += 2

	if !hasCur {
		msg := "No QA review items match this filter."
		if len(all) == 0 {
			msg = "No QA review items yet — click New Item to add one."
		}
		sc.DrawTruncated(x, y+1, iw, msg, pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	p.drawReviewStage(sc, render.Rect{X: x, Y: y, W: iw, H: max(4, bottom-y)}, cur, pal)
}

func (p *Page) drawMetricTiles(sc *render.Screen, r render.Rect, total, pending, approved, rejected int, pal render.Palette) {
	tiles := []struct {
		label string
		val   int
		col   vt.Color
	}{
		{"TOTAL", total, pal.Cyan},
		{"PENDING", pending, pal.Amber},
		{"APPROVED", approved, pal.Emerald},
		{"REJECTED / FIX", rejected, pal.Rose},
	}
	gap := 1
	tw := max(10, (r.W-gap*(len(tiles)-1))/len(tiles))
	for i, t := range tiles {
		tx := r.X + i*(tw+gap)
		w := tw
		if i == len(tiles)-1 {
			w = max(10, r.X+r.W-tx)
		}
		box := render.Rect{X: tx, Y: r.Y, W: w, H: r.H}
		sc.DrawBox(box, pal.Border, pal.Surface, false)
		sc.DrawTruncated(tx+2, r.Y+1, max(1, w-4), fmt.Sprintf("%d  %s", t.val, t.label), t.col, pal.Surface, vt.AttrBold)
	}
}

func (p *Page) drawFilterChips(sc *render.Screen, x, y, iw, total, pending, approved, rejected, changes int, pal render.Palette) {
	counts := map[string]int{
		"":                          total,
		domain.QAReviewPending:      pending,
		domain.QAReviewApproved:     approved,
		domain.QAReviewRejected:     rejected,
		domain.QAReviewNeedsChanges: changes,
	}
	cx := x
	for _, f := range statusFilters {
		lbl := fmt.Sprintf(" %s %d ", f.label, counts[f.id])
		active := p.statusFilter == f.id
		fg, bg := pal.TextDim, pal.Surface
		if active {
			fg, bg = pal.Bg, pal.SemanticColor(f.tone)
		}
		next := sc.DrawBadge(cx, y, x+iw, lbl, fg, bg, active)
		if next > cx {
			sc.AddHit(render.HitZone{
				Rect:  render.Rect{X: cx, Y: y, W: next - cx, H: 1},
				Scope: "page",
				Kind:  "qa_filter",
				ID:    f.id,
			})
			cx = next + 1
		}
	}
}

func (p *Page) drawInnerNav(sc *render.Screen, r render.Rect, recs []domain.Record, selectedID string, pal render.Palette) {
	sc.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	y := r.Y + 1
	sc.DrawTruncated(r.X+2, y, max(1, r.W-3), "SCREENS TO REVIEW", pal.Muted, pal.Surface, vt.AttrBold)
	y += 2
	lastCat := ""
	for i, rec := range recs {
		if y >= r.Y+r.H-1 {
			break
		}
		cat := strings.ToLower(strings.TrimSpace(rec.StringProp("category")))
		if cat != lastCat {
			if lastCat != "" && y < r.Y+r.H-1 {
				y++
			}
			lbl, tone := categoryLabel(cat)
			sc.DrawTruncated(r.X+2, y, max(1, r.W-3), strings.ToUpper(lbl), pal.SemanticColor(tone), pal.Surface, vt.AttrBold)
			y++
			lastCat = cat
			if y >= r.Y+r.H-1 {
				break
			}
		}
		icon, _, tone := statusMeta(rec.StringProp("status"))
		active := rec.ID == selectedID
		bg, fg, attr := pal.Surface, pal.TextDim, vt.Attr(0)
		if active {
			bg, fg, attr = pal.FocusBg, pal.Text, vt.AttrBold
			sc.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', fg, bg, 0)
			sc.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		sc.DrawText(r.X+2, y, 2, icon, pal.SemanticColor(tone), bg, vt.AttrBold)
		sc.DrawTruncated(r.X+4, y, max(1, r.W-5), rec.Title(), fg, bg, attr)
		sc.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: "page",
			Kind:  "qa_item",
			ID:    rec.ID,
			Index: i,
		})
		y++
	}
}

func (p *Page) drawReviewStage(sc *render.Screen, r render.Rect, rec domain.Record, pal render.Palette) {
	y, bottom := r.Y, r.Y+r.H

	// 1. Bordered Header & Action Card
	headH := min(6, max(4, bottom-y))
	headBox := render.Rect{X: r.X, Y: y, W: r.W, H: headH}
	sc.DrawBox(headBox, pal.Focus, pal.Surface, true)
	ix, iw := r.X+2, max(12, r.W-4)
	hy := y + 1

	icon, stLbl, stTone := statusMeta(rec.StringProp("status"))
	catLbl, catTone := categoryLabel(rec.StringProp("category"))
	tx := sc.DrawBadge(ix, hy, ix+iw, " "+icon+" "+stLbl+" ", pal.Bg, pal.SemanticColor(stTone), true) + 2
	tx = sc.DrawTruncated(tx, hy, max(8, ix+iw-tx-runewidth.StringWidth(catLbl)-4), rec.Title(), pal.Text, pal.Surface, vt.AttrBold) + 2
	if tx < ix+iw-4 {
		sc.DrawBadge(tx, hy, ix+iw, " "+catLbl+" ", pal.SemanticColor(catTone), pal.SurfaceHi, false)
	}
	hy++

	if hy < y+headH-1 {
		actionID := cmp.Or(strings.TrimSpace(rec.StringProp("actionId")), "(no action linked)")
		meta := "Target Action: " + actionID
		if rev := strings.TrimSpace(rec.StringProp("reviewedAt")); rev != "" {
			meta += "   ·   Reviewed: " + rev
		}
		sc.DrawTruncated(ix, hy, iw, meta, pal.TextDim, pal.Surface, 0)
		hy++
	}

	if hy < y+headH-1 {
		hy++ // breathing room before action buttons
	}
	if hy < y+headH-1 {
		p.drawActionButtons(sc, ix, hy, iw, pal)
	}
	y += headH + 1

	// 2. Scrollable Structured Sub-Cards: What To Test, Expected Experience, Reviewer Notes
	type cardSpec struct {
		title string
		tone  vt.Color
		lines []string
	}
	bodyW := max(16, r.W-4)
	wrapBlock := func(raw, empty string) []string {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return []string{empty}
		}
		var out []string
		for _, para := range strings.Split(raw, "\n") {
			para = strings.TrimSpace(para)
			if para == "" {
				continue
			}
			out = append(out, render.Wrap(para, bodyW)...)
		}
		if len(out) == 0 {
			return []string{empty}
		}
		return out
	}

	cards := []cardSpec{
		{title: "WHAT TO TEST", tone: pal.Cyan, lines: wrapBlock(rec.StringProp("steps"), "No test steps written yet — select Edit to add checks.")},
		{title: "EXPECTED EXPERIENCE", tone: pal.Emerald, lines: wrapBlock(rec.StringProp("expected"), "No expected outcome documented yet.")},
		{title: "REVIEWER NOTES", tone: pal.Amber, lines: wrapBlock(rec.StringProp("notes"), "No reviewer notes yet — select Edit to record bugs or approval feedback.")},
	}

	skip := p.detailScroll
	for _, card := range cards {
		if y >= bottom-2 {
			break
		}
		cardLines := card.lines
		if skip > 0 {
			if skip >= len(cardLines) {
				skip -= len(cardLines)
				continue
			}
			cardLines = cardLines[skip:]
			skip = 0
		}
		avail := bottom - y
		cardH := min(avail, len(cardLines)+3)
		if cardH < 3 {
			break
		}
		box := render.Rect{X: r.X, Y: y, W: r.W, H: cardH}
		sc.DrawBox(box, pal.Border, pal.Surface, false)
		sc.DrawTruncated(r.X+2, y, max(1, r.W-4), " "+card.title+" ", card.tone, pal.Surface, vt.AttrBold)
		for i := 0; i < len(cardLines) && y+1+i < y+cardH-1; i++ {
			sc.DrawTruncated(r.X+2, y+1+i, bodyW, cardLines[i], pal.Text, pal.Surface, 0)
		}
		y += cardH + 1
	}
}

func (p *Page) drawActionButtons(sc *render.Screen, x, y, iw int, pal render.Palette) {
	buttons := []struct {
		id    string
		label string
		fg    vt.Color
		bg    vt.Color
		bold  bool
	}{
		{id: "open_screen", label: " ▶ Open Screen ", fg: pal.Bg, bg: pal.Accent, bold: true},
		{id: "approve", label: " ✔ Approve ", fg: pal.Bg, bg: pal.Emerald, bold: true},
		{id: "reject", label: " ✖ Reject ", fg: pal.Bg, bg: pal.Rose, bold: true},
		{id: "needs_changes", label: " ⚠ Changes ", fg: pal.Bg, bg: pal.Amber, bold: true},
		{id: "reset", label: " ↺ Reset ", fg: pal.Text, bg: pal.SurfaceHi, bold: false},
		{id: "edit", label: " ✎ Edit ", fg: pal.Text, bg: pal.SurfaceHi, bold: false},
		{id: "create", label: " + New ", fg: pal.Text, bg: pal.SurfaceHi, bold: false},
	}
	bx := x
	for _, btn := range buttons {
		next := sc.DrawBadge(bx, y, x+iw, btn.label, btn.fg, btn.bg, btn.bold)
		if next > bx {
			sc.AddHit(render.HitZone{
				Rect:  render.Rect{X: bx, Y: y, W: next - bx, H: 1},
				Scope: "page",
				Kind:  "qa_action",
				ID:    btn.id,
			})
			bx = next + 1
		}
	}
}
