package usage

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

type inspLine struct {
	text, label, right string
	fg                 vt.Color
	attrs              vt.Attr
	bar                bool
	pct                float64
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	pal, scr, area := c.Palette, c.Screen, c.Area
	if area.W < 20 || area.H < 10 {
		return
	}
	p.sync(s)
	p.layout(area.W, area.H)
	scr.FillRect(area, ' ', pal.Text, pal.Bg, 0)
	now := time.Now().UTC()
	if s != nil && !s.Now().IsZero() {
		now = s.Now()
	}

	y := area.Y
	p.drawKPIStrip(c, render.Rect{X: area.X, Y: y, W: area.W, H: kpiStripH}, now)
	y += kpiStripH
	p.drawFilterBar(c, s, render.Rect{X: area.X, Y: y, W: area.W, H: filterBarH})
	y += filterBarH

	bodyH := area.Y + area.H - y
	if bodyH < 4 {
		return
	}
	var gridRect, inspRect render.Rect
	if area.W >= 100 {
		inspW := max(40, area.W*42/100)
		gridRect = render.Rect{X: area.X, Y: y, W: area.W - inspW - 1, H: bodyH}
		inspRect = render.Rect{X: area.X + gridRect.W + 1, Y: y, W: inspW, H: bodyH}
	} else {
		topH := min(max(cardHeight, bodyH*52/100), max(4, bodyH-6))
		gridRect = render.Rect{X: area.X, Y: y, W: area.W, H: topH}
		inspRect = render.Rect{X: area.X, Y: y + topH, W: area.W, H: bodyH - topH}
	}
	p.drawCardGrid(c, s, gridRect, now)
	p.drawInspector(c, inspRect, now)
}

func (p *Page) drawKPIStrip(c page.Canvas, r render.Rect, now time.Time) {
	pal, scr, k := c.Palette, c.Screen, p.kpis
	cardW := max(12, (r.W-3)/4)
	statusVal, statusTone := fmt.Sprintf("%d OK", k.OKCount), pal.Emerald
	switch {
	case k.ExhaustCount > 0:
		statusVal, statusTone = fmt.Sprintf("%d Exhausted", k.ExhaustCount), pal.Rose
	case k.WarnCount > 0:
		statusVal, statusTone = fmt.Sprintf("%d Warn · %d OK", k.WarnCount, k.OKCount), pal.Amber
	case k.OKCount == 0:
		statusVal, statusTone = fmt.Sprintf("%d Unsynced", k.UnknownCount), pal.Muted
	}
	cards := [4]struct {
		label, val, sub string
		tone            vt.Color
		refresh         bool
	}{
		{"TOTAL TOKENS", domain.FormatUsageTokens(k.TotalTokens), fmt.Sprintf("%d providers tracked", k.Total), pal.Cyan, false},
		{"TURNS (TOTAL / TODAY)", domain.FormatUsageCommas(int64(k.TotalTurns)), fmt.Sprintf("%s today · %d summaries", domain.FormatUsageCommas(int64(k.TurnsToday)), k.TotalSumms), pal.Violet, false},
		{"PROVIDERS STATUS", statusVal, fmt.Sprintf("OK:%d  Warn:%d  Exh:%d", k.OKCount, k.WarnCount, k.ExhaustCount), statusTone, false},
		{"LAST SYNCED", domain.FormatUsageAgeTime(k.LastChecked, now), "auto-cached in SQLite", pal.Sky, true},
	}
	for i, kc := range cards {
		x, w := r.X+i*(cardW+1), cardW
		if i == 3 {
			w = max(12, r.X+r.W-x)
		}
		box := render.Rect{X: x, Y: r.Y, W: w, H: r.H}
		scr.DrawCardBoxHit(box, pal.Border, pal.Surface, true, render.HitZone{})
		ix, iw := box.X+2, max(1, box.W-4)
		scr.DrawTruncated(ix, box.Y+1, iw, kc.label, pal.Muted, pal.Surface, vt.AttrBold)
		if kc.refresh && iw >= 22 {
			endX := scr.DrawTruncated(ix, box.Y+2, iw-18, kc.val, kc.tone, pal.Surface, vt.AttrBold)
			scr.DrawBadgeHit(max(endX+1, box.X+box.W-18), box.Y+2, box.X+box.W-1, "r Refresh All", pal.Bg, pal.Cyan, true,
				render.HitZone{Scope: "page", Kind: "action", ID: "refresh_all"})
		} else {
			scr.DrawTruncated(ix, box.Y+2, iw, kc.val, kc.tone, pal.Surface, vt.AttrBold)
			if box.Y+3 < box.Y+box.H-1 {
				scr.DrawTruncated(ix, box.Y+3, iw, kc.sub, pal.TextDim, pal.Surface, 0)
			}
		}
	}
}

func (p *Page) drawFilterBar(c page.Canvas, s page.Snapshot, r render.Rect) {
	pal, scr, k := c.Palette, c.Screen, p.kpis
	maxX, x := r.X+r.W, r.X
	counts := [5]int{k.Total, k.OKCount, k.WarnCount, k.ExhaustCount, k.UnknownCount}
	labels := [5]string{"All", "OK", "Warning", "Exhausted", "Unknown"}
	for i, st := range statusFilters {
		x = scr.DrawFilterChipHit(x, r.Y, maxX, fmt.Sprintf("%s %d", labels[i], counts[i]), p.statusFilter == st, pal,
			render.HitZone{Scope: "page", Kind: "status", ID: st}) + 1
	}
	if q := strings.TrimSpace(s.Search()); q != "" && x+6 < maxX {
		scr.DrawBadge(x+1, r.Y, maxX, "/ "+q, pal.Bg, pal.Amber, true)
	}
	y2 := r.Y + 1
	sx := scr.DrawTruncated(r.X, y2, 6, "Sort:", pal.Muted, pal.Bg, vt.AttrBold) + 1
	sortLabels := [4]string{"Provider", "Quota %", "Tokens", "Turns"}
	for i, sm := range sortModes {
		sx = scr.DrawFilterChipHit(sx, y2, maxX, sortLabels[i], p.sortBy == sm, pal,
			render.HitZone{Scope: "page", Kind: "sort", ID: sm}) + 1
	}
	if maxX-sx > 14 {
		scr.DrawTruncated(sx+1, y2, maxX-sx-1, "h/j/k/l grid · tab inspector · r/R refresh · f filter · s sort · / search", pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawCardGrid(c page.Canvas, s page.Snapshot, r render.Rect, now time.Time) {
	pal, scr := c.Palette, c.Screen
	if len(p.items) == 0 {
		scr.DrawCardBoxHit(r, pal.Border, pal.Surface, true, render.HitZone{})
		scr.DrawTruncated(r.X+2, r.Y+2, max(1, r.W-4), "No matching provider usage records. Press f to reset filter or R to refresh.", pal.Muted, pal.Surface, 0)
		return
	}
	cols, visRows := max(1, p.cols), max(1, r.H/cardHeight)
	colW, startIdx, rendered := max(22, (r.W-(cols-1))/cols), p.cardScroll*cols, 0
	for rowOff := 0; rowOff < visRows && r.Y+(rowOff+1)*cardHeight <= r.Y+r.H; rowOff++ {
		for col := 0; col < cols; col++ {
			idx := startIdx + rowOff*cols + col
			if idx >= len(p.items) {
				break
			}
			cx, cw := r.X+col*(colW+1), colW
			if col == cols-1 {
				cw = max(20, r.X+r.W-cx)
			}
			p.drawCard(c, s, render.Rect{X: cx, Y: r.Y + rowOff*cardHeight, W: cw, H: cardHeight}, p.items[idx], idx, now)
			rendered++
		}
	}
	if len(p.items) > rendered {
		scr.DrawScrollBadge(r.X+r.W, r.Y, startIdx, rendered, len(p.items), pal, pal.Bg)
	}
}

func (p *Page) drawCard(c page.Canvas, s page.Snapshot, box render.Rect, item domain.UsageCard, idx int, now time.Time) {
	pal, scr := c.Palette, c.Screen
	border, bg := pal.Border, pal.Surface
	if idx == p.cursor && p.pane == paneCards && c.Live {
		border, bg = pal.Focus, pal.FocusBg
	} else if idx == p.cursor {
		border, bg = pal.Cyan, pal.SurfaceHi
	}
	scr.PushOwner(item.Rec.Ref(), item.Title, box)
	defer scr.PopOwner()
	scr.DrawCardBoxHit(box, border, bg, true, render.HitZone{Scope: "page", Kind: "card", ID: item.ID, Index: idx})
	scr.MarkRecord(item.Rec, box)

	ix, iw, maxX := box.X+1, max(1, box.W-2), box.X+box.W-1
	tx := scr.DrawStarGutter(ix, box.Y+1, s != nil && s.Starred(item.Rec), bg, pal)
	stW := len(item.Status) + 5
	scr.DrawTruncated(tx, box.Y+1, max(1, maxX-tx-stW), item.Title, pal.Text, bg, vt.AttrBold)
	scr.DrawStatusChip(max(tx+1, maxX-stW), box.Y+1, maxX, item.Status, pal)

	rx := ix + 1
	if item.Plan != "" {
		rx = scr.DrawBadge(rx, box.Y+2, maxX, item.Plan, pal.Bg, pal.Violet, false) + 1
	}
	meta := cmp.Or(strings.Trim(strings.Join([]string{item.Account, item.Source}, " · "), " ·"), "uninitialized")
	scr.DrawTruncated(rx, box.Y+2, max(1, maxX-rx), meta, pal.Muted, bg, 0)

	barW := max(6, iw-15)
	for bi, q := range [3]struct {
		lbl string
		pct float64
	}{{"Sess", item.SessionPct}, {"Week", item.WeeklyPct}, {"Day ", item.DailyPct}} {
		by, qc := box.Y+3+bi, quotaTone(q.pct, pal)
		scr.DrawTruncated(ix+1, by, 4, q.lbl, pal.TextDim, bg, 0)
		scr.DrawProgressBar(ix+6, by, barW, q.pct, qc, pal.Border, bg)
		scr.DrawTruncated(ix+7+barW, by, max(1, maxX-(ix+7+barW)), fmt.Sprintf("%5s", domain.FormatUsagePct(q.pct)), qc, bg, vt.AttrBold)
	}

	statLine := fmt.Sprintf("%s tok · %s turns", domain.FormatUsageTokens(item.Tokens), domain.FormatUsageCommas(int64(item.Turns)))
	if item.TurnsToday > 0 {
		statLine += fmt.Sprintf(" (%d today)", item.TurnsToday)
	}
	if item.Cost > 0 {
		statLine += " · " + domain.FormatUsageCost(item.Cost)
	}
	scr.DrawTruncated(ix+1, box.Y+6, max(1, iw-2), statLine, pal.Cyan, bg, vt.AttrBold)
	scr.DrawTruncated(ix+1, box.Y+7, max(1, iw-2), fmt.Sprintf("Reset: %s · Synced: %s", domain.FormatUsageReset(item.ResetAt, now), domain.FormatUsageAge(item.CheckedAt, now)), pal.Muted, bg, 0)

	ax := ix + 1
	for _, b := range [3]struct{ id, lbl string }{{"refresh", "r Refresh"}, {"edit", "e Edit"}, {"open", "↵ Open"}} {
		ax = scr.DrawBadgeHit(ax, box.Y+8, maxX, b.lbl, pal.Text, pal.SurfaceHi, false,
			render.HitZone{Scope: "page", Kind: "card_action", ID: b.id, Index: idx}) + 1
	}
}

func (p *Page) drawInspector(c page.Canvas, r render.Rect, now time.Time) {
	pal, scr := c.Palette, c.Screen
	border := pal.Border
	if p.pane == paneInspector && c.Live {
		border = pal.Focus
	}
	scr.DrawCardBoxHit(r, border, pal.Surface, true, render.HitZone{Scope: "page", Kind: "inspector", ID: "inspector"})
	item, ok := p.focused()
	if !ok {
		scr.DrawTruncated(r.X+2, r.Y+2, max(1, r.W-4), "Select a provider card to inspect full usage metrics.", pal.Muted, pal.Surface, 0)
		p.inspMax = 0
		return
	}
	ix, iw, maxX := r.X+2, max(12, r.W-4), r.X+r.W-2
	stW := len(item.Status) + 5
	scr.DrawTruncated(ix, r.Y+1, max(1, iw-stW), "◔ "+item.Title, pal.Text, pal.Surface, vt.AttrBold)
	scr.DrawStatusChip(max(ix+1, maxX-stW), r.Y+1, maxX, item.Status, pal)
	scr.DrawHLine(r.X+1, r.Y+2, max(1, r.W-2), pal.Border, pal.Surface)

	lines := buildInspectorLines(item, iw, now, pal)
	viewH := max(1, r.H-5)
	p.inspMax = max(0, len(lines)-viewH)
	p.inspScroll = max(0, min(p.inspScroll, p.inspMax))
	for i := 0; i < viewH && p.inspScroll+i < len(lines); i++ {
		ln, ly := lines[p.inspScroll+i], r.Y+3+i
		if ln.bar {
			barW, qc := max(8, iw-28), quotaTone(ln.pct, pal)
			scr.DrawTruncated(ix, ly, 12, ln.label, pal.TextDim, pal.Surface, 0)
			scr.DrawProgressBar(ix+12, ly, barW, ln.pct, qc, pal.Border, pal.Surface)
			scr.DrawTruncated(ix+13+barW, ly, max(1, maxX-(ix+13+barW)), ln.right, qc, pal.Surface, vt.AttrBold)
			continue
		}
		scr.DrawTruncated(ix, ly, iw, ln.text, ln.fg, pal.Surface, ln.attrs)
	}
	if len(lines) > viewH {
		scr.DrawScrollBadge(r.X+r.W, r.Y+2, p.inspScroll, viewH, len(lines), pal, pal.Surface)
	}
	if ay := r.Y + r.H - 2; ay > r.Y+2 {
		ax := ix
		for _, btn := range [6]struct{ id, lbl string }{
			{"refresh_one", "r Refresh"}, {"refresh_all", "R All"}, {"edit", "e Edit"},
			{"new", "n New"}, {"archive", "d Archive"}, {"open", "↵ Show"},
		} {
			ax = scr.DrawBadgeHit(ax, ay, maxX, btn.lbl, pal.Text, pal.SurfaceHi, false,
				render.HitZone{Scope: "page", Kind: "action", ID: btn.id}) + 1
		}
	}
}

func buildInspectorLines(it domain.UsageCard, w int, now time.Time, pal render.Palette) []inspLine {
	var out []inspLine
	for _, r := range domain.BuildUsageInspectorRows(it, now) {
		switch {
		case r.Section:
			if len(out) > 0 {
				out = append(out, inspLine{fg: pal.Muted})
			}
			out = append(out, inspLine{text: r.Label, fg: pal.Cyan, attrs: vt.AttrBold})
		case r.Bar:
			out = append(out, inspLine{bar: true, label: r.Label, pct: r.Pct, right: r.Value})
		default:
			fg := inspectorTone(r.Tone, pal)
			text := r.Value
			if r.Label != "" {
				text = r.Label + ": " + r.Value
			}
			for i, wl := range render.Wrap(text, w) {
				if i > 0 && r.Label != "" {
					wl = "  " + wl
				}
				out = append(out, inspLine{text: wl, fg: fg})
			}
		}
	}
	return out
}

func inspectorTone(tone string, pal render.Palette) vt.Color {
	switch tone {
	case "cyan":
		return pal.Cyan
	case "violet":
		return pal.Violet
	case "amber":
		return pal.Amber
	case "dim":
		return pal.TextDim
	case "muted":
		return pal.Muted
	default:
		return pal.Text
	}
}

func quotaTone(pct float64, pal render.Palette) vt.Color {
	switch {
	case pct < 0:
		return pal.Muted
	case pct >= 95:
		return pal.Rose
	case pct >= 80:
		return pal.Amber
	default:
		return pal.Emerald
	}
}
