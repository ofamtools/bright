package nouns

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	labelW   = 10 // "Icon", "Color", "Opens on", "Mode", "Tailor"
	badgeGap = 2
	countW   = 5
)

type layout struct {
	ok, single        bool
	listX, listW      int
	listTop, listRows int
	x, w              int
	propsY            int
	pagesY, pageLines int
	actY, actRows     int
	wishY, wishRows   int
	footY             int
}

func (p *Page) layout() layout {
	w, h := p.lastW, p.lastH
	if w < 32 || h < 14 {
		return layout{}
	}
	lay := layout{ok: true, listX: 2, listTop: 3, listRows: h - 5, footY: h - 1}
	switch {
	case w >= 150:
		lay.listW = 44
	case w >= 110:
		lay.listW = 36
	case w >= 84:
		lay.listW = 30
	case w >= 60:
		lay.listW = 24
	default:
		lay.single, lay.listW = true, w-4
	}
	lay.x, lay.w = lay.listX+lay.listW+3, w-lay.listW-7
	if lay.single {
		lay.x, lay.w = 2, w-4
	}

	sections := p.det.sections()
	hasProps := slices.Contains(sections, stopProps)
	hasPages := slices.Contains(sections, stopPages)
	hasActions := slices.Contains(sections, stopActions)
	hasMissing := slices.Contains(sections, stopMissing)

	places := placePageBadges(p.det.pageList(), lay.w)
	lay.pageLines = 1
	if len(places) > 0 {
		lay.pageLines = places[len(places)-1].line + 1
	}

	fixedH := 0
	if hasProps {
		fixedH += 1 + propCount + 1
	}
	if hasPages {
		fixedH += 1 + lay.pageLines + 1
	}
	avail := max(4, lay.footY-1-(3+fixedH))
	switch {
	case hasActions && hasMissing:
		wishDesired := min(max(3, len(p.det.missingList())+2), max(3, avail/3))
		lay.actRows = max(2, avail-wishDesired-3)
		lay.wishRows = max(1, avail-lay.actRows-3)
	case hasActions:
		lay.actRows = max(2, avail-2)
	case hasMissing:
		lay.wishRows = max(2, avail-1)
	}
	if p.packed {
		// Each list takes only the rows it fills, so that the next section follows right below.
		// What a short action list leaves goes to the missing actions.
		if hasActions {
			lay.actRows = min(lay.actRows, max(1, len(p.shownActions())))
			if hasMissing {
				lay.wishRows = max(1, avail-lay.actRows-3)
			}
		}
		if hasMissing {
			lay.wishRows = min(lay.wishRows, len(p.det.missingList())+1)
		}
	}

	y := 3
	for _, sec := range sections {
		switch sec {
		case stopProps:
			lay.propsY = y
			y += 1 + propCount + 1
		case stopPages:
			lay.pagesY = y
			y += 1 + lay.pageLines + 1
		case stopActions:
			lay.actY = y
			y += 2 + lay.actRows + 1
		case stopMissing:
			lay.wishY = y
			y += 1 + lay.wishRows + 1
		}
	}
	return lay
}

type badgePlace struct{ x, line, w int }

func placePageBadges(badges []pageBadge, w int) []badgePlace {
	var out []badgePlace
	x, line := 0, 0
	for _, b := range badges {
		bw := runewidth.StringWidth(b.label) + 2
		if x > 0 && x+bw > w {
			x, line = 0, line+1
		}
		out = append(out, badgePlace{x: x, line: line, w: bw})
		x += bw + badgeGap
	}
	return out
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay := p.layout()
	if !lay.ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Nouns needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	if len(p.data.nouns()) == 0 {
		text := "No nouns match your filter."
		if strings.TrimSpace(p.search.Text()) == "" {
			text = "No nouns found."
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+1, r.W-4, text, pal.Muted, pal.Bg, 0)
		return
	}
	if !lay.single || p.side == sideNouns {
		p.drawNouns(c, lay)
	}
	if !lay.single || p.side == sideContent {
		p.drawContent(c, s, lay)
	}
	c.Screen.DrawTruncated(r.X+2, r.Y+lay.footY, r.W-4, p.hint(), pal.Muted, pal.Bg, 0)
}

func (p *Page) hint() string {
	quick := " · i icon · c color · o opens on · s sort · m modes · w wish"
	if p.side == sideNouns {
		return "j/k noun · / filter · enter tailor" + quick
	}
	switch p.stop {
	case stopProps:
		return "j/k row · enter change · e form · esc nouns" + quick
	case stopPages:
		return "h/l page · enter open · j/k up, down · esc nouns" + quick
	case stopActions:
		return "j/k action · h/l mode · enter rebind · space on/off · a bind · x unbind · esc nouns"
	case stopMissing:
		return "j/k wish · enter open or add · w add wish · esc nouns"
	}
	return "esc nouns" + quick
}

func groupTitle(group int) string {
	if group == groupHasHome {
		return "HAS HOME PAGE"
	}
	return "FALLS BACK TO SHOW"
}

func (p *Page) drawNouns(c page.Canvas, lay layout) {
	r, pal, rows := c.Area, c.Palette, p.data.nouns()
	x, w := r.X+lay.listX, lay.listW
	end := c.Screen.DrawText(x+1, r.Y+1, w, "Nouns", pal.Text, pal.Bg, vt.AttrBold)
	meta := pluralWord(len(rows), "noun")
	if q := strings.TrimSpace(p.search.Text()); q != "" {
		meta += " · /" + q
	}
	c.Screen.DrawTruncated(end+3, r.Y+1, x+w-end-3, meta, pal.Muted, pal.Bg, 0)

	wishW := 0
	if w >= 38 {
		wishW = 10
	}
	titleX := x + 6
	titleW := w - 6 - countW - 1
	if wishW > 0 {
		titleW -= wishW + 1
	}

	cur, top := p.nouns.At(len(rows)), p.nouns.Top()
	y, bottom, drawn := r.Y+lay.listTop, r.Y+lay.listTop+lay.listRows, 0
	for i := top; i < len(rows); i++ {
		row := rows[i]
		height := rowHeight(rows, i, i == top)
		if y+height > bottom {
			break
		}
		if height > 1 {
			y += height - 2
			headCol, attr := pal.Cyan, vt.AttrBold
			if row.group == groupShowFallback {
				headCol, attr = pal.Muted, 0
			}
			c.Screen.DrawTruncated(x+1, y, w-1, groupTitle(row.group), headCol, pal.Bg, attr)
			y++
		}
		bg, attr := pal.Bg, vt.Attr(0)
		if i == cur {
			attr = vt.AttrBold
			bg = pal.SurfaceHi
			if p.side == sideNouns && c.Live {
				bg = pal.FocusBg
			}
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		nounCol := pal.SemanticColor(row.colorName)
		c.Screen.SetCell(x+1, y, vt.Cell{Rune: '▎', FG: nounCol, BG: bg, Width: 1})
		c.Screen.DrawText(x+3, y, 2, row.icon, nounCol, bg, vt.AttrBold)
		c.Screen.DrawTruncated(titleX, y, titleW, row.plural, pal.Text, bg, attr)
		if wishW > 0 && row.openWishes > 0 {
			c.Screen.DrawTruncated(titleX+titleW+1, y, wishW, pluralWord(row.openWishes, "wish"), pal.Orange, bg, 0)
		}
		c.Screen.DrawText(x+w-countW, y, countW, fmt.Sprintf("%*d", countW, row.count), pal.TextDim, bg, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "noun", ID: row.kind, Index: i})
		y++
		drawn++
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, drawn, len(rows), pal, pal.Bg)
}

func (p *Page) focusOn(c page.Canvas, lay layout, stop string, y, lines int) {
	r, pal := c.Area, c.Palette
	if lines < 1 {
		lines = 1
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X + lay.x - 2, Y: y, W: lay.w + 2, H: lines}, Scope: "page", Kind: "stop", ID: stop})
	if p.side != sideContent || p.stop != stop || !c.Live {
		return
	}
	for i := range lines {
		c.Screen.SetCell(r.X+lay.x-2, y+i, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
	}
}

func (p *Page) drawContent(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal, d := c.Area, c.Palette, p.det
	if !d.known() {
		return
	}
	row := d.noun()
	x, w, right := r.X+lay.x, lay.w, r.X+lay.x+lay.w
	nounCol := pal.SemanticColor(row.colorName)

	// Header: icon + plural + kind + count + tailor status on the right.
	statusText := ""
	statusCol := pal.Muted
	if row.tailorStatus != "" {
		statusText = "tailor: " + row.tailorStatus
		statusCol = pal.StatusColor(row.tailorStatus)
	}
	statusX := right - runewidth.StringWidth(statusText)
	end := c.Screen.DrawText(x, r.Y+1, 2, row.icon, nounCol, pal.Bg, vt.AttrBold)
	end = c.Screen.DrawTruncated(end+1, r.Y+1, statusX-end-3, row.plural, pal.Text, pal.Bg, vt.AttrBold)
	meta := fmt.Sprintf("%s · %s", row.kind, pluralWord(row.count, "record"))
	if len(row.schema.Also) > 0 {
		meta += " · also: " + strings.Join(row.schema.Also, ", ")
	}
	if room := statusX - 2 - (end + 3); room >= 8 {
		c.Screen.DrawTruncated(end+3, r.Y+1, room, meta, pal.Muted, pal.Bg, 0)
	}
	if statusText != "" {
		c.Screen.DrawText(statusX, r.Y+1, w, statusText, statusCol, pal.Bg, vt.AttrBold)
	}

	for _, sec := range d.sections() {
		switch sec {
		case stopProps:
			p.drawProps(c, lay)
		case stopPages:
			p.drawPages(c, lay)
		case stopActions:
			p.drawActions(c, lay)
		case stopMissing:
			p.drawMissing(c, s, lay)
		}
	}
}

func (p *Page) drawProps(c page.Canvas, lay layout) {
	r, pal, d := c.Area, c.Palette, p.det
	row := d.noun()
	x, w := r.X+lay.x, lay.w
	y := r.Y + lay.propsY
	nounCol := pal.SemanticColor(row.colorName)

	p.focusOn(c, lay, stopProps, y, propCount+1)
	c.Screen.DrawText(x, y, w, "LOOK & HOME", pal.Cyan, pal.Bg, vt.AttrBold)

	type propRow struct {
		label, val, hint string
		valCol           vt.Color
	}
	homeCol := pal.Emerald
	if row.opensOn == domain.HomeShow {
		homeCol = pal.Amber
	}
	modeCol := pal.Muted
	if m, ok := d.mode(); ok && m.BoolProp("enabled") {
		modeCol = pal.Emerald
	}
	tailorCol := pal.TextDim
	if row.tailorStatus != "" {
		tailorCol = pal.StatusColor(row.tailorStatus)
	}
	rows := []propRow{
		{"Icon", row.icon, "i change", nounCol},
		{"Color", "● " + row.colorName, "c pick", nounCol},
		{"Opens on", d.opensOnLabel(p.data.pageTargets(), p.data.customPageList()), "o pick", homeCol},
		{"Mode", d.modeLabel(), "enter toggle · e edit", modeCol},
		{"Tailor", d.tailorLabel(), "enter open task", tailorCol},
	}

	onProps := p.side == sideContent && p.stop == stopProps && c.Live
	for i, pr := range rows {
		ly := y + 1 + i
		bg, attr := pal.Bg, vt.Attr(0)
		if onProps && i == p.propIdx {
			bg, attr = pal.FocusBg, vt.AttrBold
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
		}
		c.Screen.DrawText(x, ly, labelW, pr.label, pal.Muted, bg, 0)
		hintW := runewidth.StringWidth(pr.hint)
		room := w - labelW - 1
		if hintW > 0 && room > hintW+6 {
			room -= hintW + 2
		} else {
			hintW = 0
		}
		c.Screen.DrawTruncated(x+labelW+1, ly, room, pr.val, pr.valCol, bg, attr)
		if hintW > 0 {
			c.Screen.DrawText(x+w-hintW, ly, hintW, pr.hint, pal.Muted, bg, 0)
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "prop", Index: i})
	}
}

func (p *Page) drawPages(c page.Canvas, lay layout) {
	r, pal, pages := c.Area, c.Palette, p.det.pageList()
	x, w, right := r.X+lay.x, lay.w, r.X+lay.x+lay.w
	y := r.Y + lay.pagesY

	p.focusOn(c, lay, stopPages, y, lay.pageLines+1)
	c.Screen.DrawText(x, y, w, "SHOWS UP ON", pal.Cyan, pal.Bg, vt.AttrBold)
	onPages := p.side == sideContent && p.stop == stopPages && c.Live
	for i, at := range placePageBadges(pages, w) {
		pg := pages[i]
		fg, bg, bold := pal.Text, pal.SurfaceHi, false
		if pg.isHome {
			fg, bg, bold = pal.Bg, pal.SemanticColor(pg.color), true
		}
		if onPages && i == p.pageIdx {
			fg, bg, bold = pal.Bg, pal.Focus, true
		}
		by := y + 1 + at.line
		c.Screen.DrawBadge(x+at.x, by, right+1, pg.label, fg, bg, bold)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x + at.x, Y: by, W: at.w, H: 1}, Scope: "page", Kind: "page", ID: pg.id, Index: i})
	}
}

func (p *Page) drawActions(c page.Canvas, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, right := r.X+lay.x, lay.w, r.X+lay.x+lay.w
	y := r.Y + lay.actY
	acts := p.shownActions()

	cur, top := p.actions.At(len(acts)), p.actions.Top()
	visible := 1
	if len(acts) > 0 {
		visible = min(lay.actRows, max(1, len(acts)-top))
	}
	p.focusOn(c, lay, stopActions, y, visible+2)

	// Header row 1: ACTIONS & BINDINGS + count + sort toggle pill.
	end := c.Screen.DrawText(x, y, w, "ACTIONS & BINDINGS", pal.Cyan, pal.Bg, vt.AttrBold)
	end = c.Screen.DrawText(end+2, y, w, fmt.Sprintf("%d", len(acts)), pal.Muted, pal.Bg, 0)
	sortLabel := "with keys first"
	if p.sortMode == sortWithoutKeysFirst {
		sortLabel = "without keys first"
	}
	sortStart := end + 2
	if sortStart+runewidth.StringWidth(sortLabel)+2 < right {
		after := c.Screen.DrawBadge(sortStart, y, right, sortLabel, pal.Text, pal.SurfaceHi, false)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: sortStart, Y: y, W: after - sortStart, H: 1}, Scope: "page", Kind: "sort_pill"})
	}

	// Header row 2: mode filter tabs (all | normal | insert | filter | minor.<kind>).
	tx := x
	for _, m := range modeFilterOrder {
		lbl := p.modeTabLabel(m)
		fg, bg, bold := pal.TextDim, pal.Surface, false
		if m == p.modeFilter {
			fg, bg, bold = pal.Bg, pal.Cyan, true
		}
		after := c.Screen.DrawBadge(tx, y+1, right, lbl, fg, bg, bold)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: tx, Y: y + 1, W: after - tx, H: 1}, Scope: "page", Kind: "mode_tab", ID: m})
		tx = after + 1
		if tx >= right-2 {
			break
		}
	}

	if len(acts) == 0 {
		c.Screen.DrawTruncated(x, y+2, w, "No actions or bindings in this mode · a adds a binding", pal.Muted, pal.Bg, 0)
		return
	}

	onActions := p.side == sideContent && p.stop == stopActions && c.Live
	keyW := 10
	modeW := 16
	if w < 64 {
		modeW = 10
	}
	drawn := 0
	for i := 0; i < lay.actRows && top+i < len(acts); i++ {
		idx := top + i
		e := acts[idx]
		ly := y + 2 + i
		bg, attr := pal.Bg, vt.Attr(0)
		if onActions && idx == cur {
			bg, attr = pal.FocusBg, vt.AttrBold
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
		} else if idx == cur && p.side == sideContent && p.stop == stopActions {
			bg = pal.SurfaceHi
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
		}

		// Key column
		keyStr, keyCol := "—", pal.Muted
		if e.hasBinding && e.key != "" {
			if e.enabled {
				keyStr, keyCol = e.key, pal.Gold
			} else {
				keyStr, keyCol = e.key+" (off)", pal.Muted
			}
		}
		c.Screen.DrawTruncated(x, ly, keyW, keyStr, keyCol, bg, vt.AttrBold)

		// Mode column
		modeStr := cmp.Or(e.mode, "normal")
		if e.shared {
			modeStr += " · shared"
		}
		c.Screen.DrawTruncated(x+keyW+1, ly, modeW, modeStr, pal.TextDim, bg, 0)

		// Title + action ID
		titleX := x + keyW + 1 + modeW + 1
		room := right - titleX
		if room > 4 {
			text := e.title
			if e.actionID != "" && !strings.EqualFold(e.title, e.actionID) {
				text += "  " + e.actionID
			}
			text += e.marks
			titleCol := pal.Text
			if e.hasBinding && !e.enabled {
				titleCol = pal.Muted
			}
			c.Screen.DrawTruncated(titleX, ly, room, text, titleCol, bg, attr)
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "action", ID: e.actionID, Index: idx})
		drawn++
	}
	c.Screen.DrawScrollBadge(right, y, top, drawn, len(acts), pal, pal.Bg)
}

func (p *Page) drawMissing(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal, d := c.Area, c.Palette, p.det
	row, missing := d.noun(), d.missingList()
	x, w, right := r.X+lay.x, lay.w, r.X+lay.x+lay.w
	y := r.Y + lay.wishY

	total := len(missing) + 1 // +1 for the "+ Add a missing action…" row
	cur, top := p.missing.At(total), p.missing.Top()
	p.focusOn(c, lay, stopMissing, y, min(lay.wishRows, max(1, total-top))+1)

	end := c.Screen.DrawText(x, y, w, "MISSING ACTIONS", pal.Cyan, pal.Bg, vt.AttrBold)
	note := pluralWord(len(missing), "wish") + " · w add"
	if row.tailorStatus == "done" {
		note += " (open even when done)"
	}
	c.Screen.DrawTruncated(end+2, y, right-end-2, note, pal.Muted, pal.Bg, 0)

	onMissing := p.side == sideContent && p.stop == stopMissing && c.Live
	drawn := 0
	for i := 0; i < lay.wishRows && top+i < total; i++ {
		idx := top + i
		ly := y + 1 + i
		bg, attr := pal.Bg, vt.Attr(0)
		if onMissing && idx == cur {
			bg, attr = pal.FocusBg, vt.AttrBold
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
		}
		if idx == len(missing) {
			c.Screen.DrawTruncated(x, ly, w, "+ Write down a missing action for "+row.plural+"…", pal.Emerald, bg, attr)
		} else {
			m := missing[idx]
			glyph, gcol := "○", pal.Orange
			switch m.status {
			case "done":
				glyph, gcol = "✓", pal.Emerald
			case "in_progress":
				glyph, gcol = "●", pal.Blue
			}
			c.Screen.DrawText(x, ly, 2, glyph, gcol, bg, vt.AttrBold)
			age := domain.AgeSince(m.rec.UpdatedAt, s.Now())
			ageW := runewidth.StringWidth(age)
			room := w - 2 - ageW - 2
			fg := pal.Text
			if m.status == "done" {
				fg = pal.Muted
			}
			c.Screen.DrawTruncated(x+2, ly, room, m.title, fg, bg, attr)
			c.Screen.DrawText(right-ageW, ly, ageW, age, pal.Muted, bg, 0)
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "missing", Index: idx})
		drawn++
	}
	c.Screen.DrawScrollBadge(right, y, top, drawn, total, pal, pal.Bg)
}
