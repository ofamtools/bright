package tasks

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// hubLayout is where the parts of the hub are. drawHub and settleHub share it.
type hubLayout struct {
	x, w        int
	classic     bool
	hdrLines    []hubDetailLine
	titleShown  int
	bodyShown   int
	titleGap    int // blank breathing row between task title and details callout
	tabsGap     int // blank breathing row before Overview tabs
	maxHdrLines int
	firstW      int
	tabY        int
	listY       int
	bottom      int
	dotsY       int
	dotRows     int
	hasDivider  bool
	filterBar   bool
	pager       bool
	pills       refpill.Set
	avail       int
	composer    composerBox
	// The drawer of the lanes layout shows the whole body and scrolls it.
	drawer  bool
	body    []view.RichLine
	bodyTop int // first body line shown
	bodyMax int // the most bodyTop can be
	bodyGap int // blank rows around the body
}

// hubMetrics is false when there is no room for a list.
func (p *Page) hubMetrics(r render.Rect, t domain.Record, pages int, s page.Snapshot) (hubLayout, bool) {
	if r.W < 6 || r.H < 3 {
		return hubLayout{}, false
	}
	lay := hubLayout{x: r.X + 3, w: r.W - 4, classic: classicHub(s), composer: p.composer(r, t, s), pills: refpill.For(s)}
	if p.lanesLayout(s) {
		lay = drawerHead(s, lay, r.Y, t, p.drawerSkip(t.ID))
	} else {
		pills := runewidth.StringWidth(t.StringProp("status")) + runewidth.StringWidth(t.StringProp("priority"))
		if lay.classic {
			pills += 14 // for their brackets and gaps
		} else {
			pills += 12 // for status glyph + semantic badges and gap
		}
		lay.firstW = max(8, lay.w-pills)
		bodyW := max(1, lay.w-4)
		if lay.classic {
			bodyW = max(1, lay.w-2)
		}
		lay.hdrLines = hubDetailLinesWithNotes(s, t, lay.pills, lay.firstW, bodyW)
		aboveComp := max(1, lay.composer.above()-r.Y)
		maxAllowed := max(1, aboveComp-2)
		if aboveComp >= 10 {
			if s.Flag("ui.tasks_detail_right", false) {
				maxAllowed = max(4, aboveComp-5)
			} else {
				maxAllowed = max(4, aboveComp/2)
			}
		}
		lay.maxHdrLines = min(len(lay.hdrLines), maxAllowed)
		for i := range lay.maxHdrLines {
			if lay.hdrLines[i].isBody {
				lay.bodyShown++
			} else {
				lay.titleShown++
			}
		}
		if !lay.classic {
			if aboveComp >= 6 {
				lay.tabsGap = 1
			}
			if lay.bodyShown > 0 && aboveComp >= 8 {
				lay.titleGap = 1
			}
		}
		lay.tabY = r.Y + lay.maxHdrLines + lay.titleGap + lay.tabsGap
	}
	lay.listY = lay.tabY + 1
	lay.bottom = lay.composer.above()
	if lay.bottom <= lay.listY {
		return lay, false
	}
	dotRows := inlineDotRows(t, s)
	lay.dotsY = lay.bottom
	if dotRows > 0 && lay.bottom-lay.listY > dotRows+3 {
		lay.dotRows = dotRows
		lay.dotsY = lay.bottom - dotRows
		lay.bottom = lay.dotsY - 1
	}
	// The rule also underlines the open tab, so it goes last when there is little room.
	least := 4
	if !lay.classic {
		least = 2
	}
	if lay.hasDivider = lay.bottom-lay.listY >= least; lay.hasDivider {
		lay.listY++
	}
	if lay.filterBar = p.hasPages() && lay.bottom-lay.listY >= 4 && s.Flag("ui.tasks_hub_filter_bar", true); lay.filterBar {
		lay.listY++
	}
	if lay.pager = pages > 1 && lay.bottom-lay.listY >= 2; lay.pager {
		lay.bottom--
	}
	lay.avail = max(1, lay.bottom-lay.listY)
	return lay, true
}

func (p *Page) drawHub(c page.Canvas, r render.Rect, t domain.Record, groups hubGroups, s page.Snapshot) {
	if r.W < 6 || r.H < 3 {
		return
	}
	pal := c.Palette
	active := p.hubFocused(s) && c.Live
	border := pal.Border
	if active {
		border = pal.Focus
	}
	p.drawHubEdge(c, r, border, s)

	open, _, _, _ := p.activeSectionPager(t.ID, groups, s)
	bottomPages := open.count()
	// When broken out by kind, each section draws its own inline pager; keep the bottom
	// sticky bar only for Thread, combined mode, or active `=` page-number jump input.
	if p.hubTab != threadTab && artifactsByKind(s) && p.jumping == "" {
		bottomPages = 1
	}
	lay, hasList := p.hubMetrics(r, t, bottomPages, s)
	p.drawHubHeader(c, lay, r.Y, t, s)
	p.drawHubTabs(c, lay, groups, active && p.composing == "", s)
	target := p.hubTarget(t, s)
	if !hasList {
		lay.composer.draw(c, nil, target)
		return
	}
	listActive := active && p.composing == "" && !p.paneFilterFocus
	x, w, maxX := lay.x, lay.w, lay.x+lay.w
	if p.hubTab == threadTab && threadCardsEnabled(s) {
		cards, cardPage := p.buildThreadCardList(t.ID, lay.w, groups[threadTab-1], pal, s)
		hintsList := newHubList([]hubSection{{group: threadTab - 1, rows: cardPage.rows(), total: len(groups[threadTab-1]), paged: cardPage, hasPager: cardPage.count() > 1}}, nil, clamp(p.hubIdx, len(cardPage.rows())), lay.w)
		lay.composer.draw(c, p.hubHints(hintsList, lay.w, pal, s), target)
		if lay.filterBar {
			p.drawFilterBar(c, x, lay.listY-1, w, t.ID, groups[artifactTab-1], active && p.composing == "", s)
		}
		if lay.pager {
			p.drawPager(c, x, lay.bottom, w, open)
		}
		focused, _ := cards.focused()
		start := cards.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
		insetH := 0
		if !p.paneFilterFocus {
			insetH = c.Inset.Height(focused.Ref(), w, lay.avail-2)
		}
		if insetH > 0 {
			cards = cards.withInset(insetH)
			start = cards.scrollToEnd(start, lay.avail)
		}
		area := render.Rect{X: x, Y: lay.listY, W: w, H: lay.bottom - lay.listY}
		drawn := cards.draw(c, area, start, listActive, p.threadCardsEmptyHint(s), func(ref domain.Ref) bool { return p.expanded[ref] }, p.hubSearchMatcher(s, "turn"), p.hubHighlightEnabled(s), s)
		if y := lay.composer.ruleRow(); y >= 0 {
			cards.drawBadge(c, maxX, y, start, drawn)
		}
		if lay.dotRows > 0 {
			c.Screen.DrawHLine(x, lay.dotsY-1, w, pal.Border, pal.Bg)
			drawInlineDots(c.Screen, x, lay.dotsY, w, lay.dotRows, t, pal.Bg, pal, s)
		}
		return
	}

	list := p.buildHubList(t.ID, lay.w, lay.avail, groups, pal, s)
	lay.composer.draw(c, p.hubHints(list, lay.w, pal, s), target)
	if lay.filterBar {
		p.drawFilterBar(c, x, lay.listY-1, w, t.ID, groups[artifactTab-1], active && p.composing == "", s)
	}
	if lay.pager {
		p.drawPager(c, x, lay.bottom, w, open)
	}
	focused, _ := list.focused()
	start := list.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
	insetH := c.Inset.Height(focused.Ref(), w-render.StarGutterWidth, lay.avail-2)
	if insetH > 0 {
		list = list.withRoom(insetH)
		start = list.scrollToEnd(start, lay.avail)
	}
	area := render.Rect{X: x, Y: lay.listY, W: w, H: lay.bottom - lay.listY}
	matcher := p.hubSearchMatcher(s, p.hubFilterTargetKind())
	drawn := list.draw(c, area, start, insetH, listActive, matcher, p.hubHighlightEnabled(s), s)
	if lay.classic {
		list.drawBadge(c, maxX, r.Y+1, start, drawn)
	} else if y := lay.composer.ruleRow(); y >= 0 {
		list.drawBadge(c, maxX, y, start, drawn)
	}
	if lay.dotRows > 0 {
		c.Screen.DrawHLine(x, lay.dotsY-1, w, pal.Border, pal.Bg)
		drawInlineDots(c.Screen, x, lay.dotsY, w, lay.dotRows, t, pal.Bg, pal, s)
	}
}

func drawSpans(scr *render.Screen, x, y, maxX int, spans []hubSpan, bg vt.Color) int {
	for _, sp := range spans {
		if x >= maxX {
			break
		}
		x = scr.DrawTruncated(x, y, maxX-x, sp.text, sp.col, bg, sp.attr)
	}
	return x
}

func drawHubLine(c page.Canvas, ln hubLine, cols hubColumns, x, y, maxX int, bg vt.Color, matcher domain.FilterMatcher, highlight bool) {
	pal := c.Palette
	if ln.owner >= 0 {
		x = c.Screen.DrawStarGutter(x, y, ln.starred, bg, pal)
	}
	left := x
	if ln.prefix != "" {
		var attr vt.Attr
		if ln.prefixB {
			attr = vt.AttrBold
		}
		x = c.Screen.DrawTruncated(x, y, max(0, maxX-x), ln.prefix, ln.prefixCol, bg, attr)
	}
	if ln.spans != nil {
		drawSpans(c.Screen, x, y, maxX, ln.spans, bg)
		return
	}
	textCol := ln.textCol
	if textCol.IsDefault() {
		textCol = pal.Text
	}
	// styledText draws the text of ln.md, with its pills, and marks what the search found in it.
	styledText := func(from, width int, spans []domain.Span) int {
		var end int
		if runewidth.StringWidth(ln.text) > width {
			end = ln.md.Draw(c.Screen, from, y, width-1, bg, pal)
			end = c.Screen.DrawText(end, y, 1, "…", ln.md.FG, bg, 0)
		} else {
			end = ln.md.Draw(c.Screen, from, y, width, bg, pal)
		}
		searchbox.MarkMatches(c.Screen, from, y, width, ln.text, spans, pal)
		return end
	}
	drawText := func(from, width int, text string, col vt.Color, attr vt.Attr) int {
		if width <= 0 {
			return from
		}
		var spans []domain.Span
		if highlight && ln.owner >= 0 && !matcher.IsEmpty() {
			spans = matcher.Spans(text)
		}
		if ln.md != nil && text == ln.text {
			return styledText(from, width, spans)
		}
		if len(spans) > 0 {
			return searchbox.DrawHighlighted(c.Screen, from, y, width, text, col, bg, attr, spans, pal, true)
		}
		return c.Screen.DrawTruncated(from, y, width, text, col, bg, attr)
	}
	const gap = 2
	if ln.columns {
		cell := func(from, to int, text string, col vt.Color, attr vt.Attr) {
			drawText(from, max(0, min(to, maxX)-from), text, col, attr)
		}
		tagAttr := vt.AttrBold
		if ln.dimmed {
			tagAttr = 0
		}
		tagX, metaX := left+cols.tag, left+cols.meta
		cell(x, tagX-gap, firstLine(ln.text), textCol, ln.textAttr)
		cell(tagX, metaX-gap, ln.tag, ln.tagCol, tagAttr)
		cell(metaX, maxX, ln.meta, pal.Muted, 0)
		return
	}
	if ln.text != "" {
		textW := maxX - x
		if tagW := runewidth.StringWidth(ln.tag) + gap; ln.tag != "" && textW-tagW >= 12 {
			textW -= tagW
		}
		x = drawText(x, textW, ln.text, textCol, ln.textAttr)
	}
	if ln.tag != "" && x+gap < maxX {
		if ln.text != "" {
			x += gap
		}
		x = c.Screen.DrawTruncated(x, y, maxX-x, ln.tag, ln.tagCol, bg, vt.AttrBold)
	}
	if ln.meta != "" && x+gap < maxX {
		if ln.text != "" || ln.tag != "" {
			x += gap
		}
		c.Screen.DrawTruncated(x, y, maxX-x, ln.meta, pal.Muted, bg, 0)
	}
}

func taskHeaderGlyph(status string, pal render.Palette) (string, vt.Color) {
	switch status {
	case "done":
		return "✓", pal.StatusColor("done")
	case "in_progress":
		return "●", pal.StatusColor("in_progress")
	case "review":
		return "◉", pal.StatusColor("review")
	case "blocked":
		return "✗", pal.StatusColor("blocked")
	default:
		return "◆", pal.Amber
	}
}

func (p *Page) drawHubHeader(c page.Canvas, lay hubLayout, y int, t domain.Record, s page.Snapshot) {
	if lay.drawer {
		p.drawDrawerHead(c, lay, y, t, s)
		return
	}
	pal, x, w, maxX := c.Palette, lay.x, lay.w, lay.x+lay.w
	status, prio := t.StringProp("status"), t.StringProp("priority")
	glyph, col := taskHeaderGlyph(status, pal)
	if lay.classic {
		g, colName := s.Style("task")
		col = pal.SemanticColor(colName)
		if status == "done" {
			glyph, col = "✓", pal.Muted
		} else if status == "in_progress" {
			glyph = "●"
		} else {
			glyph = g
		}
	}

	rowY := y
	bodyStarted := false
	noteStarted := false
	for i := range lay.maxHdrLines {
		dl := lay.hdrLines[i]
		if dl.isBody && !bodyStarted {
			bodyStarted = true
			rowY += lay.titleGap
		}
		if i > 0 {
			if !lay.classic && dl.isNote {
				railCol := nonFocusGutterColor(pal.Amber, pal)
				c.Screen.FillRect(render.Rect{X: x, Y: rowY, W: w, H: 1}, ' ', pal.Text, pal.Surface, 0)
				c.Screen.DrawText(x, rowY, 2, "▎ ", railCol, pal.Surface, vt.AttrBold)
				prefix := "  "
				if !noteStarted {
					noteStarted = true
					prefix = notesGutterGlyph + " "
				}
				c.Screen.DrawText(x+2, rowY, 2, prefix, railCol, pal.Surface, vt.AttrBold)
				line := dl.text
				if i == lay.maxHdrLines-1 && lay.maxHdrLines < len(lay.hdrLines) {
					rem := len(lay.hdrLines) - lay.maxHdrLines + 1
					line = fmt.Sprintf("… (+%d more lines)", rem)
					c.Screen.DrawTruncated(x+4, rowY, max(0, w-5), line, pal.Amber, pal.Surface, vt.AttrItalic)
				} else {
					dl.rich.Draw(c.Screen, x+4, rowY, max(0, w-5), lay.pills, refpill.Look{FG: pal.TextDim, BG: pal.Surface, Live: true, Cut: true, Scope: "page"}, pal)
				}
				rowY++
				continue
			}
			if !lay.classic && dl.isBody {
				// Editorial details callout: subtle elevated surface with left semantic rail and crisp full-contrast text.
				c.Screen.FillRect(render.Rect{X: x, Y: rowY, W: w, H: 1}, ' ', pal.Text, pal.Surface, 0)
				c.Screen.DrawText(x, rowY, 2, "▎ ", pal.Cyan, pal.Surface, vt.AttrBold)
				line := dl.text
				if i == lay.maxHdrLines-1 && lay.maxHdrLines < len(lay.hdrLines) {
					rem := len(lay.hdrLines) - lay.maxHdrLines + 1
					line = fmt.Sprintf("… (+%d more lines)", rem)
					c.Screen.DrawTruncated(x+2, rowY, max(0, w-3), line, pal.Cyan, pal.Surface, vt.AttrItalic)
				} else {
					dl.rich.Draw(c.Screen, x+2, rowY, max(0, w-3), lay.pills, refpill.Look{FG: pal.Text, BG: pal.Surface, Live: true, Cut: true, Scope: "page"}, pal)
				}
				rowY++
				continue
			}
			attr := vt.AttrBold
			fg := pal.Text
			if dl.isNote {
				attr = 0
				fg = pal.TextDim
			} else if dl.isBody {
				attr = 0
			}
			line := dl.text
			if i == lay.maxHdrLines-1 && lay.maxHdrLines < len(lay.hdrLines) {
				rem := len(lay.hdrLines) - lay.maxHdrLines + 1
				line = fmt.Sprintf("… (+%d more lines)", rem)
				c.Screen.DrawTruncated(x+2, rowY, max(0, w-2), line, pal.Cyan, pal.Bg, vt.AttrItalic)
				rowY++
				continue
			}
			look := refpill.Look{FG: fg, BG: pal.Bg, Attrs: attr, Live: true, Scope: "page"}
			if dl.isBody {
				tx := x + 2
				if dl.isNote && !noteStarted {
					noteStarted = true
					tx = c.Screen.DrawText(tx, rowY, 2, notesGutterGlyph+" ", fg, pal.Bg, attr)
				}
				dl.rich.Draw(c.Screen, tx, rowY, max(0, maxX-tx), lay.pills, look, pal)
			} else {
				lay.pills.Draw(c.Screen, x+2, rowY, max(0, w-2), line, look, pal)
			}
			rowY++
			continue
		}

		hx := c.Screen.DrawText(x, rowY, 2, glyph+" ", col, pal.Bg, vt.AttrBold)
		hx = lay.pills.Draw(c.Screen, hx, rowY, min(lay.firstW, maxX-hx), dl.text, refpill.Look{FG: pal.Text, BG: pal.Bg, Attrs: vt.AttrBold, Live: true, Scope: "page"}, pal) + 2
		if lay.classic {
			if status != "" && hx < maxX-4 {
				hx = c.Screen.DrawBadge(hx, rowY, maxX, "["+status+"]", pal.Bg, pal.SemanticColor(status), true) + 1
			}
			if prio != "" && hx < maxX-2 {
				c.Screen.DrawBadge(hx, rowY, maxX, "["+prio+"]", pal.Bg, pal.SemanticColor(prio), true)
			}
			rowY++
			continue
		}

		// Right-aligned semantic pill badges (paired symbol + high-contrast color, never dimmed).
		badgeW := 0
		statusLabel := ""
		if status != "" {
			statusLabel = glyph + " " + status
			badgeW += runewidth.StringWidth(statusLabel) + 2
		}
		if prio != "" {
			if badgeW > 0 {
				badgeW++
			}
			badgeW += runewidth.StringWidth(prio) + 2
		}
		bx := max(hx, maxX-badgeW)
		if statusLabel != "" && bx < maxX-2 {
			stFG, stBG := pal.Bg, pal.StatusColor(status)
			if status == "todo" {
				stFG, stBG = pal.Text, pal.SurfaceHi
			}
			bx = c.Screen.DrawBadge(bx, rowY, maxX, statusLabel, stFG, stBG, true) + 1
		}
		if prio != "" && bx < maxX-2 {
			prFG, prBG := pal.SemanticColor(prio), pal.SurfaceHi
			if prio == "p0" || prio == "p1" {
				prFG, prBG = pal.Bg, pal.SemanticColor(prio)
			}
			c.Screen.DrawBadge(bx, rowY, maxX, prio, prFG, prBG, true)
		}
		rowY++
	}
}

func threadCardCount(turns []domain.Record) int {
	if len(turns) == 0 {
		return 0
	}
	seen := make(map[string]bool, len(turns))
	n := 0
	for _, tr := range turns {
		pid := strings.TrimSpace(tr.StringProp("paneId"))
		if pid == "" {
			n++
			continue
		}
		if !seen[pid] {
			seen[pid] = true
			n++
		}
	}
	return n
}

// tabLabels fits the names of the tabs in w cells: with counts if there is room, then
// without, then shorter. from is the first tab to draw so that the open one is in view.
func tabLabels(open int, groups hubGroups, threadCards bool, w int) (names, counts []string, gap, from int) {
	names = []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"}
	counts = make([]string, len(names))
	for i, g := range groups {
		n := len(g)
		if i+1 == threadTab && threadCards {
			n = threadCardCount(g)
		}
		counts[i+1] = fmt.Sprintf(" %d", n)
	}
	none := make([]string, len(names))
	short := []string{"Over", "Lane", "Pane", "Art", "Thr"}
	width := func(names, counts []string, gap int) int {
		return runewidth.StringWidth(strings.Join(names, "")+strings.Join(counts, "")) + gap*(len(names)-1)
	}
	for _, try := range []struct {
		names, counts []string
		gap           int
	}{{names, counts, 3}, {names, counts, 2}, {names, none, 3}, {names, none, 2}, {names, none, 1}, {short, none, 2}, {short, none, 1}} {
		if width(try.names, try.counts, try.gap) <= w {
			return try.names, try.counts, try.gap, 0
		}
	}
	for from = 0; from < open && width(short[from:open+1], nil, 1) > w; from++ {
	}
	return short, none, 1, from
}

func hubTabAccent(idx int, pal render.Palette) vt.Color {
	switch idx {
	case 1:
		return pal.Cyan
	case 2:
		return pal.Violet
	case 3:
		return pal.Amber
	case 4:
		return pal.Emerald
	default:
		return pal.Cyan
	}
}

func (p *Page) drawHubTabs(c page.Canvas, lay hubLayout, groups hubGroups, active bool, s page.Snapshot) {
	pal, x, y, maxX := c.Palette, lay.x, lay.tabY, lay.x+lay.w
	if lay.hasDivider {
		c.Screen.DrawHLine(x, y+1, lay.w, pal.Border, pal.Bg)
	}
	openCol := pal.Cyan
	if active {
		openCol = pal.Focus
	}
	if lay.classic {
		p.drawBadgeTabs(c, lay, groups, openCol)
		return
	}
	names, counts, gap, from := tabLabels(p.hubTab, groups, threadCardsEnabled(s), lay.w)
	for i := from; i < len(names) && x < maxX; i++ {
		startX := x
		tabCol := hubTabAccent(i, pal)
		hasItems := i == 0 || len(groups[i-1]) > 0
		fg, countCol, bg, attr := pal.Text, tabCol, pal.Bg, vt.Attr(0)
		countAttr := vt.AttrBold
		if i == p.hubTab {
			fg, countCol, bg, attr = pal.Text, openCol, pal.Surface, vt.AttrBold
			if !lay.hasDivider {
				attr |= vt.AttrUnderline
			}
		} else if !hasItems {
			fg, countCol, countAttr = pal.Slate, pal.Muted, 0
		}
		end := drawSpans(c.Screen, x, y, maxX, []hubSpan{{names[i], fg, attr}, {counts[i], countCol, countAttr}}, bg)
		if end > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y, W: end - startX, H: 1},
				Scope: "page",
				Kind:  "hub_tab",
				ID:    taskTabs[i],
				Index: i,
			})
		}
		if i == p.hubTab && lay.hasDivider {
			c.Screen.DrawText(x, y+1, end-x, strings.Repeat("━", end-x), openCol, pal.Bg, vt.AttrBold)
		}
		x = end + gap
	}
}

// drawBadgeTabs is the classic look: the open tab is a badge.
func (p *Page) drawBadgeTabs(c page.Canvas, lay hubLayout, groups hubGroups, openCol vt.Color) {
	pal, x, maxX := c.Palette, lay.x, lay.x+lay.w
	gap := 2
	if lay.w < 62 {
		gap = 1
	}
	for i, label := range []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"} {
		if x >= maxX {
			break
		}
		startX := x
		fg := pal.Muted
		if i > 0 {
			if lay.w >= 48 {
				label += fmt.Sprintf("(%d)", len(groups[i-1]))
			}
			if len(groups[i-1]) > 0 {
				fg = pal.TextDim
			}
		}
		var end int
		if i == p.hubTab {
			end = c.Screen.DrawBadge(x, lay.tabY, maxX, "["+label+"]", pal.Bg, openCol, true)
			x = end + 1
		} else {
			end = c.Screen.DrawTruncated(x, lay.tabY, maxX-x, label, fg, pal.Bg, 0)
			x = end + gap
		}
		if end > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: lay.tabY, W: end - startX, H: 1},
				Scope: "page",
				Kind:  "hub_tab",
				ID:    taskTabs[i],
				Index: i,
			})
		}
	}
}
