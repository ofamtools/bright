package tasks

import (
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"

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
	dotRule     bool // a rule stands above the dots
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
	dotRows := dotstrip.RecordRows(t, s)
	// The strip gets shorter when there is little room, so that the list keeps its rows.
	if room := lay.bottom - lay.listY - 4; dotRows > 0 && room > 0 {
		lay.dotRows = min(dotRows, room)
		lay.dotsY = lay.bottom - lay.dotRows
		// Rows by type start with their names, so they take the place of the rule and not of the list.
		lay.bottom = lay.dotsY
		if lay.dotRule = dotstrip.Rows(s.Dots(t)) < 2; lay.dotRule {
			lay.bottom--
		}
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
		p.drawComposer(c, lay.composer, nil, target, s)
		return
	}
	listActive := active && p.composing == "" && !p.paneFilterFocus
	x, w, maxX := lay.x, lay.w, lay.x+lay.w
	if p.hubTab == threadTab && threadCardsEnabled(s) {
		cards, cardPage := p.buildThreadCardList(t.ID, lay.w, groups[threadTab-1], pal, s)
		hintsList := newHubList([]hubSection{{group: threadTab - 1, rows: cardPage.rows(), total: len(groups[threadTab-1]), paged: cardPage, hasPager: cardPage.count() > 1}}, nil, clamp(p.hubIdx, len(cardPage.rows())), lay.w)
		p.drawComposer(c, lay.composer, p.hubHints(hintsList, lay.w, s), target, s)
		if lay.filterBar {
			p.drawFilterBar(c, x, lay.listY-1, w, t.ID, groups[artifactTab-1], active && p.composing == "", s)
		}
		if lay.pager {
			p.drawPager(c, x, lay.bottom, w, open, s)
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
		drawHubDots(c, lay, t, s)
		return
	}

	list := p.buildHubList(t.ID, lay.w, lay.avail, groups, pal, s)
	p.drawComposer(c, lay.composer, p.hubHints(list, lay.w, s), target, s)
	if lay.filterBar {
		p.drawFilterBar(c, x, lay.listY-1, w, t.ID, groups[artifactTab-1], active && p.composing == "", s)
	}
	if lay.pager {
		p.drawPager(c, x, lay.bottom, w, open, s)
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
	drawn := p.drawHubList(c, list, area, start, insetH, listActive, matcher, s)
	if lay.classic {
		list.drawBadge(c, maxX, r.Y+1, start, drawn)
	} else if y := lay.composer.ruleRow(); y >= 0 {
		list.drawBadge(c, maxX, y, start, drawn)
	}
	drawHubDots(c, lay, t, s)
}

// drawHubDots draws the dots of the task below the list.
func drawHubDots(c page.Canvas, lay hubLayout, t domain.Record, s page.Snapshot) {
	if lay.dotRule {
		c.Screen.DrawHLine(lay.x, lay.dotsY-1, lay.w, c.Palette.Border, c.Palette.Bg)
	}
	dotstrip.DrawRecord(c.Screen, lay.x, lay.dotsY, lay.w, lay.dotRows, t, c.Palette.Bg, c.Palette, s)
}

// drawHubList draws the lines from start on in area, with the inset below the focused row, and returns how
// many it drew. active shows the focus.
func (p *Page) drawHubList(c page.Canvas, l hubList, area render.Rect, start, insetH int, active bool, matcher domain.FilterMatcher, s page.Snapshot) int {
	shown, inset := l.shownFrom(start, area.H, insetH)
	focused, _ := l.focused()
	// Rows with columns all leave the same room for dots, so that the columns line up.
	columns, columnsW := l.columnsFor(area.W, page.RightDotsWidth(l.records(), (area.W-30)/4, s))
	lines, first, last := make([]declarative.Line, len(shown)), make([]bool, len(shown)), -1
	records := l.records()
	for i, ln := range shown {
		lines[i] = declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field {
			return []value.Field{
				declarative.Flag("on", active && ln.owner >= 0 && l.isAt(ln.owner)), declarative.Flag("owned", ln.owner >= 0), declarative.Flag("starred", ln.starred),
			}
		}}
		if ln.owner >= 0 && ln.owner != last && ln.owner < len(records) {
			last, first[i], lines[i].Record = ln.owner, true, records[ln.owner]
		}
	}
	highlight := p.hubHighlightEnabled(s)
	place := render.Rect{X: area.X - 1, Y: area.Y, W: area.W + 1, H: len(shown)}
	p.sheets["hub"].draw(c, place, nil, lines, func(_ string, at declarative.Place) {
		ln, y, end := shown[at.Line], at.Rect.Y, area.X+area.W
		if ln.owner >= 0 {
			id := ""
			if ln.owner < len(records) {
				id = records[ln.owner].ID
			}
			c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: place.X, Y: y, W: place.W, H: 1}, Scope: "page", Kind: "hub_row", ID: id, Index: ln.owner})
		}
		if first[at.Line] {
			rec := lines[at.Line].Record
			c.Screen.MarkRecord(rec, render.Rect{X: area.X, Y: y, W: area.W, H: 1})
			dots, from := page.DrawRightDots, area.X+22
			if ln.columns {
				from = area.X + columnsW
			}
			if ln.dimmed {
				dots = page.DrawMutedRightDots
			}
			end = dots(c.Screen, from, end, y, rec, at.Back, c.Palette, s)
		}
		if ln.columns {
			end = area.X + columnsW
		}
		drawHubLine(c, ln, columns, at.Rect.X, y, end, at.Back, matcher, highlight)
		if ln.subagents.ID != "" {
			x := at.Rect.X + runewidth.StringWidth(ln.prefix)
			dotstrip.DrawSubagents(c.Screen, x, y, end-x, ln.subagents, at.Back, c.Palette, s)
		}
	}, s)
	if inset >= 0 {
		c.Inset.Draw(focused.Ref(), render.Rect{X: area.X + render.StarGutterWidth, Y: area.Y + inset, W: area.W - render.StarGutterWidth, H: area.H - 2})
	}
	return len(shown)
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

func taskHeaderGlyph(status string) (sign, tone string) {
	switch status {
	case "done":
		return "✓", colorName(status)
	case "in_progress":
		return "●", colorName(status)
	case "review":
		return "◉", colorName(status)
	case "blocked":
		return "✗", colorName(status)
	}
	return "◆", "amber"
}

// drawHubHeader draws the title of a task with its chips, and below it what lay has room for: more of the
// title, the details and the notes.
func (p *Page) drawHubHeader(c page.Canvas, lay hubLayout, y int, t domain.Record, s page.Snapshot) {
	if lay.drawer {
		p.drawDrawerHead(c, lay, y, t, s)
		return
	}
	status, pal := t.StringProp("status"), c.Palette
	glyph, tone := taskHeaderGlyph(status)
	if lay.classic {
		sign, color := s.Style("task")
		switch status {
		case "done":
			glyph, tone = "✓", "muted"
		case "in_progress":
			tone = colorName(color)
		default:
			glyph, tone = sign, colorName(color)
		}
	}
	lines := make([]declarative.Line, lay.maxHdrLines)
	height, body, noted := 0, false, false
	for i := range lines {
		dl, space := lay.hdrLines[i], 0
		if dl.isBody && !body {
			body, space = true, lay.titleGap
		}
		look := hubHeadLook{callout: (dl.isBody || dl.isNote) && !lay.classic && i > 0, tone: "cyan"}
		switch {
		case i == 0:
			look.rail, look.tone = glyph+" ", tone
		case look.callout:
			look.rail = "▎ "
		}
		if dl.isNote && i > 0 {
			if look.tone = "dim"; look.callout {
				look.tone, look.lead = "amber", "  "
			}
			if !noted {
				noted, look.lead = true, notesGutterGlyph+" "
			}
		}
		if i > 0 && i == len(lines)-1 && len(lines) < len(lay.hdrLines) {
			look.more = fmt.Sprintf("… (+%d more lines)", len(lay.hdrLines)-len(lines)+1)
			if !look.callout {
				look.tone, look.lead = "cyan", ""
			}
		}
		height += space + 1
		lines[i] = declarative.Line{Key: strconv.Itoa(i), Height: space + 1, Values: func() []value.Field {
			return []value.Field{
				number("space", space), declarative.Flag("callout", look.callout), declarative.Flag("dimmed", dl.isNote),
				declarative.Toned("rail", look.rail, look.tone), declarative.Toned("lead", look.lead, look.tone),
				declarative.Toned("more", look.more, look.tone),
			}
		}}
	}
	area := render.Rect{X: lay.x, Y: y, W: lay.w, H: height}
	p.sheets["head"].draw(c, area, nil, lines, func(_ string, at declarative.Place) {
		dl, r := lay.hdrLines[at.Line], at.Rect
		look := refpill.Look{FG: at.Fore, BG: at.Back, Attrs: at.Attrs, Live: true, Cut: dl.isBody && !lay.classic, Scope: "page"}
		if at.Line > 0 && dl.isBody {
			dl.rich.Draw(c.Screen, r.X, r.Y, r.W, lay.pills, look, pal)
			return
		}
		if look.Attrs = vt.AttrBold; at.Line > 0 {
			lay.pills.Draw(c.Screen, r.X, r.Y, r.W, dl.text, look, pal)
			return
		}
		end := lay.pills.Draw(c.Screen, r.X, r.Y, min(lay.firstW, r.W), dl.text, look, pal) + 2
		p.drawBar(c, end, r.Y, r.X+r.W-end, "", headChips(r.X+r.W-end, glyph, t, lay.classic), s)
	}, s)
}

// hubHeadLook is how a line of the header starts. more is said in its place when others have no room.
type hubHeadLook struct {
	callout                bool // it stands on a color
	rail, lead, more, tone string
}

// headChips are the status and the priority: at the right, or after the title in the classic look.
func headChips(w int, glyph string, t domain.Record, classic bool) *bar {
	line, status, prio := newBar(w), t.StringProp("status"), t.StringProp("priority")
	if classic {
		if status != "" && line.room() > 4 {
			line.chip("["+status+"]", "bg", colorName(status)).skip(1)
		}
		if prio != "" && line.room() > 2 {
			line.chip("["+prio+"]", "bg", colorName(prio))
		}
		return line
	}
	wide := 0
	for _, label := range []string{status, prio} {
		if label != "" {
			wide += runewidth.StringWidth(label) + 3
		}
	}
	if status != "" {
		wide += runewidth.StringWidth(glyph + " ")
	}
	if line.skip(line.room() - max(0, wide-1)); status != "" && line.room() > 2 {
		tone, fill := statusChip(status)
		line.chip(glyph+" "+status, tone, fill).skip(1)
	}
	if prio != "" && line.room() > 2 {
		tone, fill := prioChip(prio)
		line.chip(prio, tone, fill)
	}
	return line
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
func (m *hubMemo) tabLabels(open int, groups hubGroups, threadCards bool, w int) (names, counts []string, gap, from int) {
	names = []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"}
	counts = make([]string, len(names))
	for i, g := range groups {
		n := len(g)
		if i+1 == threadTab && threadCards {
			n = m.threadCount.read(m.rowsKey(g), func() int { return threadCardCount(g) })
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

var hubTabTones = []string{"cyan", "cyan", "violet", "amber", "emerald"}

func (p *Page) drawHubTabs(c page.Canvas, lay hubLayout, groups hubGroups, active bool, s page.Snapshot) {
	line, open, from, to := newBar(lay.w), "cyan", 0, 0
	if active {
		open = "focus"
	}
	if lay.classic {
		p.badgeTabs(line, groups, open)
	} else {
		names, counts, gap, first := p.index.tabLabels(p.hubTab, groups, threadCardsEnabled(s), lay.w)
		for i := first; i < len(names); i++ {
			name := declarative.Word{Text: names[i], Tone: "text"}
			count := declarative.Word{Text: counts[i], Tone: hubTabTones[i], Weight: "bold"}
			start := line.used()
			if i == p.hubTab {
				name.Weight, count.Tone = "bold", open
				if !lay.hasDivider {
					name.Weight = "bold underline"
				}
			} else if i > 0 && len(groups[i-1]) == 0 {
				name.Tone, count.Tone, count.Weight = "slate", "muted", ""
			}
			if line.words(name, count).zone("hub_tab", taskTabs[i], i); i == p.hubTab {
				line.fill("surface")
				from, to = start, line.used()
			}
			line.skip(gap)
		}
	}
	p.drawBar(c, lay.x, lay.tabY, lay.w, "", line, s)
	if lay.hasDivider { // it also underlines the open tab
		rule := func(sign string, n int) string { return strings.Repeat(sign, max(0, n)) }
		under := newBar(lay.w).text(rule("─", from), "border", "").text(rule("━", to-from), open, "bold").text(rule("─", lay.w-to), "border", "")
		p.drawBar(c, lay.x, lay.tabY+1, lay.w, "", under, s)
	}
}

// badgeTabs is the classic look: the open tab is a badge.
func (p *Page) badgeTabs(line *bar, groups hubGroups, open string) {
	gap, w := 2, line.room()
	if w < 62 {
		gap = 1
	}
	for i, label := range []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"} {
		tone := "muted"
		if i > 0 {
			if w >= 48 {
				label += fmt.Sprintf("(%d)", len(groups[i-1]))
			}
			if len(groups[i-1]) > 0 {
				tone = "dim"
			}
		}
		if i == p.hubTab {
			line.chip("["+label+"]", "bg", open).zone("hub_tab", taskTabs[i], i).skip(1)
		} else {
			line.text(label, tone, "").zone("hub_tab", taskTabs[i], i).skip(gap)
		}
	}
}
