package feed

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/composer"
	"bright/internal/render"
	"bright/internal/vt"
)

// RowCols holds the 4 horizontal zones of a columns-layout Feed row.
type RowCols struct {
	Gutter render.Rect
	Card   render.Rect
	Shell  render.Rect
	Extra  render.Rect
}

// ComputeRowCols computes the 4-zone horizontal layout for a Feed row.
func ComputeRowCols(x, y, totalW, h int) RowCols {
	const gap = 1
	gw := gutterWidth
	if totalW < 40 {
		gw = 4
	}
	cardW := max(20, totalW*40/100)
	if gw+gap+cardW > totalW {
		cardW = max(16, totalW-gw-gap)
	}
	cardX := x + gw + gap
	remX := cardX + cardW + gap
	remW := totalW - (remX - x)

	shellW := 0
	extraX := remX
	extraW := 0
	if remW >= 24 {
		reserveExtra := min(14, max(8, remW/5))
		if remW-reserveExtra-gap >= 18 {
			shellW = min(cardW, remW-reserveExtra-gap)
			extraX = remX + shellW + gap
			extraW = totalW - (extraX - x)
		} else {
			shellW = remW
		}
	} else if remW > 0 {
		extraW = remW
	}

	return RowCols{
		Gutter: render.Rect{X: x, Y: y, W: gw, H: h},
		Card:   render.Rect{X: cardX, Y: y, W: cardW, H: h},
		Shell:  render.Rect{X: remX, Y: y, W: shellW, H: h},
		Extra:  render.Rect{X: extraX, Y: y, W: extraW, H: h},
	}
}

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	if in.W < 30 || in.H < 12 {
		return
	}
	p.lastW, p.lastH = in.W, in.H
	contentW := in.W - 6
	_, replying := s.Replying()
	compH := p.composer.HeightFor(contentW, composer.Info{
		Typing:   p.composing,
		Compact:  replying,
		Snapshot: s,
	})
	yOff := 1 + 2 + compH + 1

	if p.signalsView {
		sigs := p.signalRecords(s)
		if len(sigs) == 0 {
			p.sigList.Reset()
			return
		}
		if !replying {
			avail := max(1, (in.H-1)-(yOff+2))
			p.sigList.Select(p.cursor, len(sigs))
			p.sigList.SettleWithScrolloff(len(sigs), avail, in.Scrolloff)
		}
		return
	}

	if openAgentQuestionCount(s) > 0 && yOff+2 < in.H {
		yOff += 2
	}
	turns := p.filteredTurns(s)
	if len(turns) == 0 {
		p.scroll = 0
		p.viewBottom = 0
		return
	}
	if replying {
		return
	}
	curIdx := clamp(p.cursor, len(turns))
	availH := in.H - yOff
	innerW := max(20, contentW-4)
	columns := feedLayoutMode(s) == "columns"
	cardInnerW := max(14, ComputeRowCols(3, yOff, contentW, 6).Card.W-4)
	first := min(p.scroll, curIdx)
	for first < curIdx {
		used := 0
		for i := first; i <= curIdx; i++ {
			used += p.rowHeight(turns[i], columns, cardInnerW, innerW, availH, s) + 1
		}
		if used <= availH {
			break
		}
		first++
	}
	used := 0
	lastVis := first
	for i := first; i < len(turns); i++ {
		h := p.rowHeight(turns[i], columns, cardInnerW, innerW, availH, s)
		if i > first && used+h > availH {
			break
		}
		lastVis = i
		used += h + 1
	}
	p.scroll = first
	p.viewBottom = lastVis
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 30 || r.H < 12 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	// Multi-facet toggleable filter strip.
	c.Screen.DrawText(padX, y, 6, "Feed", pal.Text, pal.Bg, vt.AttrBold)
	fx := padX + 6
	if sc, ok := page.ActiveScope(s); ok {
		fx = drawScopeChip(c.Screen, fx, y, padX+contentW, sc, pal)
	}
	fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, "F u Unread", p.unreadOnly, pal)
	fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, "F s Starred", p.starredOnly, pal)
	fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, "F w Active", p.activeOnly, pal)
	fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, "F l Live", p.isLiveOnly(s), pal)
	fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, "F k Task", p.taskOnly, pal)
	qLabel := fmt.Sprintf("Q Signals (%d)", len(p.signalRecords(s)))
	fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, qLabel, p.signalsView, pal)
	if sq := strings.TrimSpace(s.Search()); sq != "" {
		fx = c.Screen.DrawFilterChip(fx, y, padX+contentW, "/ "+render.Truncate(sq, 16), true, pal)
	}
	c.Screen.DrawText(fx+1, y, max(0, padX+contentW-fx-1), "F 0 clear · f cycle view · h/l turns · * star", pal.Muted, pal.Bg, 0)
	y += 2

	// Prompt Composer Box.
	_, replying := s.Replying()
	prof := p.activeProfile(s)
	compH := p.composer.Draw(page.Canvas{
		Screen:  c.Screen,
		Area:    render.Rect{X: padX, Y: y, W: contentW, H: (r.Y + r.H) - y},
		Palette: pal,
		Live:    c.Live,
	}, composer.Info{
		Typing:       c.Live && p.composing,
		Compact:      replying,
		Snapshot:     s,
		TaskLabel:    s.TaskTitle(p.composer.Task()),
		TargetLabel:  s.PaneTitle(p.composer.Target()),
		ProfileLabel: prof.Title(),
	})
	y += compH + 1

	// Signals / Questions / Artifacts View (`Q` toggle).
	if p.signalsView {
		p.drawSignals(c, render.Rect{X: padX, Y: y, W: contentW, H: (r.Y + r.H) - y}, s)
		return
	}

	// Compact Needs-Your-Input banner whenever an agent has an open question.
	if openQ := openAgentQuestionCount(s); openQ > 0 && y+2 < r.Y+r.H {
		c.Screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Bg, pal.RunningBg, 0)
		c.Screen.DrawTruncated(padX+1, y, contentW-2,
			fmt.Sprintf("? %d open agent question(s) waiting on you — press g q for [8] Questions (batch answer) · Q signals", openQ),
			pal.Amber, pal.RunningBg, vt.AttrBold)
		y += 2
	}

	turns := p.filteredTurns(s)
	curIdx := clamp(p.cursor, len(turns))
	if len(turns) == 0 {
		c.Screen.DrawText(padX, y+1, contentW, "No turns matching current filters. Press i to compose or Q for captured signals.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	bottom := r.Y + r.H
	availH := bottom - y
	innerW := max(20, contentW-4)
	columns := feedLayoutMode(s) == "columns"
	cardInnerW := max(14, ComputeRowCols(padX, y, contentW, 6).Card.W-4)
	height := func(i int) int {
		return p.rowHeight(turns[i], columns, cardInnerW, innerW, availH, s)
	}

	replyBox := render.Rect{X: padX, W: contentW, H: availH - 6}
	if columns {
		replyBox.X += gutterWidth + 1
		replyBox.W -= gutterWidth + 1
	}
	thread := turns[curIdx].Ref()
	replyH := c.Inset.Height(thread, replyBox.W, replyBox.H)
	maxCurH := availH
	if full := c.Inset.FullHeight(thread, replyBox.W, replyBox.H); full > 0 {
		maxCurH = availH - full
		if height(curIdx) > maxCurH {
			replyH = full
		}
	}

	first := min(p.scroll, curIdx)
	for first < curIdx {
		used := replyH
		for i := first; i <= curIdx; i++ {
			used += height(i) + 1
		}
		if used <= availH {
			break
		}
		first++
	}

	if columns {
		for i := first; i < len(turns); i++ {
			tr := turns[i]
			cardH, dotRows := p.measureColumnRow(tr, cardInnerW, s)
			if i == curIdx && replyH > 0 {
				cardH = min(cardH, maxCurH)
			}
			if y+cardH > bottom {
				if i == curIdx && bottom-y >= 5 {
					cardH = bottom - y
				} else {
					break
				}
			}
			selected := c.Live && i == curIdx
			p.drawColumnRow(c, padX, y, contentW, cardH, dotRows, tr, selected, s)
			y += cardH
			if i == curIdx {
				replyBox.Y = y
				y += c.Inset.Draw(thread, replyBox)
			}
			y++
		}
		return
	}

	for i := first; i < len(turns); i++ {
		tr := turns[i]
		expanded := p.expanded[tr.ID]
		promptLines, respLines, cardH, dotRows := p.measureStackedCard(tr, innerW, availH, s)
		room := bottom - y
		if i == curIdx {
			room = min(room, maxCurH)
		}
		if cardH > room {
			if i == curIdx && (room >= 5 || replyH > 0) {
				cardH = room
				maxResp := max(1, cardH-dotRows-3-len(promptLines))
				if len(respLines) > maxResp {
					respLines = respLines[len(respLines)-maxResp:]
				}
			} else {
				break
			}
		}

		status := effectiveCardStatus(tr, s)
		selected := c.Live && i == curIdx
		bg := pal.Surface
		border := pal.Border
		if status == "running" || status == "working" || status == "needs_input" {
			bg = pal.RunningBg
			border = pal.Amber
		}
		if selected {
			bg = pal.FocusBg
			border = pal.Focus
		}

		c.Screen.DrawBox(render.Rect{X: padX, Y: y, W: contentW, H: cardH}, border, bg, true)
		if selected {
			for ry := y + 1; ry < y+cardH-1; ry++ {
				c.Screen.SetCell(padX, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}

		hx := padX + 2
		foldGlyph := "▸"
		if expanded {
			foldGlyph = "▾"
		}
		hx = c.Screen.DrawText(hx, y+1, 2, foldGlyph, pal.Muted, bg, 0)
		dot := "○"
		if tr.BoolProp("unread") || status == "running" || status == "working" || status == "needs_input" {
			dot = "●"
		}
		hx = c.Screen.DrawText(hx, y+1, 2, dot, pal.SemanticColor(status), bg, vt.AttrBold)

		taskLbl := s.TaskTitle(effectiveTurnTaskID(tr, s))
		if taskLbl != "" {
			hx = c.Screen.DrawTruncated(hx, y+1, 28, "◆ "+taskLbl, pal.Text, bg, vt.AttrBold) + 2
		}
		if pTitle := s.PaneTitle(tr.StringProp("paneId")); pTitle != "" {
			hx = c.Screen.DrawTruncated(hx, y+1, 20, "▸ "+pTitle, pal.Cyan, bg, 0) + 2
		}
		statusLabel := strings.ToUpper(status)
		hx = c.Screen.DrawBadge(hx, y+1, padX+contentW-2, statusLabel, pal.Bg, pal.SemanticColor(status), true) + 1

		arts := s.Artifacts(tr.StringProp("paneId"), tr.StringProp("taskId"))
		if len(arts) > 0 && hx < padX+contentW-24 {
			hx = c.Screen.DrawText(hx, y+1, 20, fmt.Sprintf("▤ %d artifacts (V)", len(arts)), pal.Emerald, bg, vt.AttrBold)
		}

		hint := "space expand · v pane"
		if expanded {
			hint = "space collapse · v pane"
		}
		if len(hint)+2 < contentW-(hx-padX) {
			c.Screen.DrawText(padX+contentW-len(hint)-2, y+1, len(hint), hint, pal.Muted, bg, 0)
		}

		rowY := y + 2
		for _, pl := range promptLines {
			if rowY >= y+cardH-dotRows-1 {
				break
			}
			c.Screen.DrawTruncated(padX+2, rowY, innerW, pl, pal.Text, bg, vt.AttrBold)
			rowY++
		}
		for li, line := range respLines {
			if rowY >= y+cardH-dotRows-1 {
				break
			}
			prefix := "  "
			if li == 0 {
				prefix = "└ "
			}
			c.Screen.DrawTruncated(padX+2, rowY, innerW, prefix+line, pal.TextDim, bg, 0)
			rowY++
		}

		drawInlineDots(c.Screen, padX+2, y+cardH-dotRows-1, innerW, dotRows, tr, bg, pal, s)
		y += cardH
		if i == curIdx {
			replyBox.Y = y
			y += c.Inset.Draw(thread, replyBox)
		}
		y++
	}
}

func (p *Page) rowHeight(tr domain.Record, columns bool, cardInnerW, innerW, availH int, s page.Snapshot) int {
	if columns {
		h, _ := p.measureColumnRow(tr, cardInnerW, s)
		return h
	}
	_, _, h, _ := p.measureStackedCard(tr, innerW, availH, s)
	return h
}

func (p *Page) measureColumnRow(tr domain.Record, cardInnerW int, s page.Snapshot) (cardH int, dotRows int) {
	dotRows = inlineDotRows(tr, s)
	switch p.cardViewMode(tr) {
	case viewTurns:
		cardH = 9 + dotRows
	default:
		summary := summaryLines(tr, cardInnerW, s)
		tagRow := 0
		if len(tr.Tags()) > 0 {
			tagRow = 1
		}
		cardH = 3 + max(1, len(summary)) + tagRow + dotRows
		if cardH < 6 {
			cardH = 6
		}
	}
	return cardH, dotRows
}

func (p *Page) measureStackedCard(tr domain.Record, innerW, availH int, s page.Snapshot) (promptLines []string, respLines []string, cardH, dotRows int) {
	dotRows = inlineDotRows(tr, s)
	expanded := p.expanded[tr.ID]
	maxRespLines := 3
	if expanded {
		maxRespLines = max(12, availH-dotRows-6)
	}

	prompt := tr.StringProp("prompt")
	if expanded {
		promptLines = wrapText(prompt, innerW)
		if len(promptLines) > 4 {
			promptLines = promptLines[:4]
		}
	} else {
		promptLines = []string{prompt}
	}

	rawLines := splitNonEmpty(tr.StringProp("response"))
	if len(rawLines) == 0 {
		if pid := tr.StringProp("paneId"); pid != "" {
			if liveTail := s.RecentLines(pid, max(3, maxRespLines)); len(liveTail) > 0 {
				rawLines = liveTail
			}
		}
	}

	if expanded {
		for _, l := range rawLines {
			respLines = append(respLines, wrapText(l, innerW-2)...)
		}
		if len(respLines) > maxRespLines {
			respLines = respLines[len(respLines)-maxRespLines:]
		}
	} else {
		if len(rawLines) > 3 {
			more := len(rawLines) - 3
			respLines = append([]string(nil), rawLines[:3]...)
			respLines[2] = fmt.Sprintf("%s  (+%d more — space to expand)", respLines[2], more)
		} else {
			respLines = rawLines
		}
	}

	cardH = max(4, 3+len(promptLines)+len(respLines))
	return promptLines, respLines, cardH + dotRows, dotRows
}

func (p *Page) drawColumnRow(c page.Canvas, x, y, totalW, cardH, dotRows int, tr domain.Record, selected bool, s page.Snapshot) {
	boxH := cardH
	_, dotOpts := s.Dots(tr)
	dot, dotFocused := s.FocusedDot()
	hasDetailRow := dotRows == 2 && selected && dotFocused && dotOpts.FocusIdx >= 0
	if hasDetailRow && boxH > 5 {
		boxH--
	}
	cols := ComputeRowCols(x, y, totalW, boxH)
	viewMode := p.cardViewMode(tr)

	effCol, effExtraIdx := colPrimary, -1
	if selected {
		effCol, effExtraIdx, _ = p.effectiveSideFocus(tr, s)
	}

	p.drawGutter(c, cols.Gutter, tr, selected, viewMode, s)

	cardDotRows := dotRows
	if hasDetailRow {
		cardDotRows = 1
	}
	primaryFocused := selected && effCol == colPrimary
	p.drawPrimaryCard(c, cols.Card, tr, primaryFocused, viewMode, cardDotRows, s)

	primaryShell, extraPanes := p.childPanes(tr.StringProp("paneId"), s)
	if primaryShell != nil && cols.Shell.W >= 18 {
		shellFocused := selected && effCol == colShell
		drawSideShellCard(c, cols.Shell, *primaryShell, shellFocused, 1+len(extraPanes))
	}
	if len(extraPanes) > 0 && cols.Extra.W >= 4 {
		extraFocusIdx := -1
		if selected && effCol == colExtra {
			extraFocusIdx = effExtraIdx
		}
		drawExtraSidePaneDots(c.Screen, cols.Extra, extraPanes, extraFocusIdx, c.Palette)
	}

	if hasDetailRow {
		detailX := cols.Card.X
		detailW := max(12, totalW-(detailX-x))
		c.Screen.FillRect(render.Rect{X: detailX, Y: y + boxH, W: detailW, H: 1}, ' ', c.Palette.Text, c.Palette.FocusBg, 0)
		render.DrawDotDetail(c.Screen, detailX+1, y+boxH, detailW-2, dot, c.Palette, c.Palette.FocusBg)
	}
}

func (p *Page) drawGutter(c page.Canvas, r render.Rect, tr domain.Record, selected bool, viewMode int, s page.Snapshot) {
	if r.W < 3 || r.H < 3 {
		return
	}
	pal := c.Palette
	bg := pal.Bg
	if selected {
		bg = pal.FocusBg
	}
	c.Screen.FillRect(r, ' ', pal.Muted, bg, 0)
	if selected {
		for ry := r.Y; ry < r.Y+r.H; ry++ {
			c.Screen.SetCell(r.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}

	status := effectiveCardStatus(tr, s)
	stCol := pal.SemanticColor(status)
	dot := "○"
	if tr.BoolProp("unread") || status == "running" || status == "working" || status == "needs_input" {
		dot = "●"
	}
	gx := r.X + 1
	gw := max(1, r.W-1)
	c.Screen.DrawText(gx, r.Y+1, 2, dot, stCol, bg, vt.AttrBold)
	if isTurnOrPaneStarred(tr, s) && gw >= 4 {
		c.Screen.DrawText(gx+2, r.Y+1, 2, "★", pal.Amber, bg, vt.AttrBold)
	}
	if r.H >= 4 {
		c.Screen.DrawTruncated(gx, r.Y+2, gw, statusShortCode(status), stCol, bg, vt.AttrBold)
	}
	if r.H >= 5 {
		c.Screen.DrawTruncated(gx, r.Y+3, gw, collapsedViewShort(viewMode), pal.Cyan, bg, 0)
	}
	if r.H >= 6 {
		if tr.BoolProp("pinned") {
			c.Screen.DrawTruncated(gx, r.Y+4, gw, "PIN", pal.Violet, bg, vt.AttrBold)
		} else if tr.BoolProp("unread") {
			c.Screen.DrawTruncated(gx, r.Y+4, gw, "NEW", pal.Emerald, bg, 0)
		}
	}
}

func (p *Page) drawPrimaryCard(c page.Canvas, box render.Rect, tr domain.Record, selected bool, viewMode, dotRows int, s page.Snapshot) {
	pal := c.Palette
	status := effectiveCardStatus(tr, s)
	bg := pal.Surface
	border := pal.Border
	if status == "running" || status == "working" || status == "needs_input" {
		bg = pal.RunningBg
		border = pal.Amber
	}
	if selected {
		bg = pal.FocusBg
		border = pal.Focus
	}
	c.Screen.DrawBox(box, border, bg, true)
	if selected {
		for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
			c.Screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}

	ix := box.X + 2
	iw := max(8, box.W-4)
	maxX := box.X + box.W - 2
	hx := ix

	viewHint := "f " + collapsedViewShort(viewMode)
	rightEnd := maxX
	if rightEnd-len(viewHint) > hx {
		rightEnd -= len(viewHint)
		c.Screen.DrawText(rightEnd, box.Y+1, len(viewHint), viewHint, pal.Muted, bg, 0)
		rightEnd--
	}
	if pTurns, pOff := p.paneTurns(tr, s); len(pTurns) > 1 {
		pager := fmt.Sprintf("‹%d/%d›", len(pTurns)-pOff, len(pTurns))
		if rightEnd-len(pager) > hx+8 {
			rightEnd -= len(pager)
			c.Screen.DrawText(rightEnd, box.Y+1, len(pager), pager, pal.Cyan, bg, vt.AttrBold)
			rightEnd--
		}
	}
	if taskLbl := s.TaskTitle(effectiveTurnTaskID(tr, s)); taskLbl != "" {
		hx = c.Screen.DrawTruncated(hx, box.Y+1, min(iw/2, max(6, rightEnd-hx)), "◆ "+taskLbl, pal.Amber, bg, vt.AttrBold) + 1
	}
	if pTitle := s.PaneTitle(tr.StringProp("paneId")); pTitle != "" && hx < rightEnd-4 {
		c.Screen.DrawTruncated(hx, box.Y+1, max(4, rightEnd-hx), "▸ "+pTitle, pal.Cyan, bg, 0)
	}

	contentTop := box.Y + 2
	contentBottom := box.Y + box.H - 1 - dotRows

	switch viewMode {
	case viewTurns:
		turns := turnsForCard(tr, s)
		lines := buildConversationLines(turns, iw, pal, s)
		scroll := p.cardScroll[cardViewKey(tr)]
		avail := max(1, contentBottom-contentTop)
		if scroll > max(0, len(lines)-avail) {
			scroll = max(0, len(lines)-avail)
		}
		for row := 0; row < avail && scroll+row < len(lines); row++ {
			ln := lines[scroll+row]
			if ln.isSep && ln.text == "" {
				continue
			}
			c.Screen.DrawTruncated(ix, contentTop+row, iw, ln.prefix+ln.text, ln.fg, bg, ln.attrs)
		}
	default:
		rowY := contentTop
		for _, sl := range summaryLines(tr, iw, s) {
			if rowY >= contentBottom {
				break
			}
			c.Screen.DrawTruncated(ix, rowY, iw, sl, pal.Text, bg, 0)
			rowY++
		}
		if tags := tr.Tags(); len(tags) > 0 && rowY < contentBottom {
			drawTagChips(c.Screen, ix, rowY, maxX, tags, pal, s)
		}
	}

	drawInlineDots(c.Screen, ix, box.Y+box.H-dotRows-1, iw, dotRows, tr, bg, pal, s)
}

func drawSideShellCard(c page.Canvas, box render.Rect, shellRec domain.Record, focused bool, childCount int) {
	pal := c.Palette
	st := cmp.Or(shellRec.StringProp("runStatus"), shellRec.StringProp("status"), "idle")
	bg := pal.Surface
	border := pal.Border
	if focused {
		bg = pal.FocusBg
		border = pal.Focus
	}
	c.Screen.DrawBox(box, border, bg, true)
	if focused {
		for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
			c.Screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}
	ix := box.X + 2
	iw := max(6, box.W-4)
	maxX := box.X + box.W - 2
	hx := c.Screen.DrawText(ix, box.Y+1, 2, "▸", pal.SemanticColor(st), bg, vt.AttrBold)
	hx = c.Screen.DrawTruncated(hx, box.Y+1, max(4, maxX-hx-len(st)-3), shellRec.Title(), pal.Cyan, bg, vt.AttrBold) + 1
	if hx < maxX-2 {
		c.Screen.DrawBadge(hx, box.Y+1, maxX, strings.ToUpper(st), pal.Bg, pal.SemanticColor(st), true)
	}
	body := render.Rect{X: ix, Y: box.Y + 2, W: iw, H: max(1, box.H-3)}
	cmdLine := cmp.Or(shellRec.StringProp("command"), "side shell")
	c.Screen.DrawTruncated(body.X, body.Y, body.W, cmdLine, pal.Muted, bg, vt.AttrItalic)
	if body.H >= 2 {
		if cwd := strings.TrimSpace(shellRec.StringProp("cwd")); cwd != "" {
			c.Screen.DrawTruncated(body.X, body.Y+1, body.W, cwd, pal.TextDim, bg, 0)
		} else {
			hint := "space expand · f PTY"
			if focused {
				hint = "enter/i/a attach · h card · s spawn"
				if childCount > 1 {
					hint = "enter/i/a attach · >/< cycle · h card"
				}
			}
			c.Screen.DrawTruncated(body.X, body.Y+1, body.W, hint, pal.Muted, bg, 0)
		}
	}
	if focused && body.H >= 3 {
		hint := "enter/i/a attach · h card · s spawn"
		if childCount > 1 {
			hint = "enter/i/a attach · >/< cycle · l extra"
		}
		c.Screen.DrawTruncated(body.X, body.Y+2, body.W, hint, pal.Muted, bg, 0)
	}
}

func drawExtraSidePaneDots(scr *render.Screen, box render.Rect, extras []domain.Record, focusIdx int, pal render.Palette) {
	if box.W < 4 || box.H < 3 {
		return
	}
	focused := focusIdx >= 0 && focusIdx < len(extras)
	bg := pal.Bg
	hdrFG := pal.Muted
	var hdrAttr vt.Attr
	innerX := box.X
	innerW := box.W
	if focused {
		bg = pal.FocusBg
		hdrFG = pal.Focus
		hdrAttr = vt.AttrBold
		scr.FillRect(box, ' ', pal.Text, bg, 0)
		for ry := box.Y; ry < box.Y+box.H; ry++ {
			scr.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		if box.W >= 6 {
			innerX = box.X + 1
			innerW = box.W - 1
		}
	}
	scr.DrawTruncated(innerX, box.Y+1, innerW, fmt.Sprintf("+%d pane", len(extras)), hdrFG, bg, hdrAttr)
	dots := make([]domain.DotSpec, 0, len(extras))
	for _, p := range extras {
		dots = append(dots, domain.DotSpec{
			Ref:    p.Ref(),
			Kind:   p.Kind,
			Glyph:  "▸",
			Color:  "violet",
			Status: cmp.Or(p.StringProp("runStatus"), p.StringProp("status")),
			Label:  p.Title(),
			Edge:   "parentId",
		})
	}
	opts := render.DotRenderOptions{
		Style:    domain.DotStyleBlocks,
		MaxDots:  max(1, innerW/4),
		FocusIdx: focusIdx,
		RowBG:    bg,
	}
	render.DrawDotStrip(scr, innerX, box.Y+2, innerW, dots, pal, opts)
	if focused && box.H >= 4 {
		scr.DrawTruncated(innerX, box.Y+3, innerW, extras[focusIdx].Title(), pal.Text, bg, vt.AttrBold)
		if box.H >= 5 {
			scr.DrawTruncated(innerX, box.Y+4, innerW, "enter attach · P promote", pal.Muted, bg, 0)
		}
	}
}

func (p *Page) drawSignals(c page.Canvas, r render.Rect, s page.Snapshot) {
	pal := c.Palette
	sigs := p.signalRecords(s)
	y := r.Y
	c.Screen.DrawText(r.X, y, r.W, fmt.Sprintf("CAPTURED SIGNALS, QUESTIONS & ARTIFACTS (%d) — a answer · o open · D diff · c copy · Q back to turns", len(sigs)), pal.Emerald, pal.Bg, vt.AttrBold)
	y += 2
	if len(sigs) == 0 {
		c.Screen.DrawText(r.X, y, r.W, "No captured signals yet. PRs, links, docs, snippets, and agent questions appear here automatically.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	cur := clamp(p.cursor, len(sigs))
	sigAvail := max(1, (r.Y+r.H-1)-y)
	// Fit a local copy so Draw never mutates state.
	view := p.sigList
	view.Select(cur, len(sigs))
	view.Settle(len(sigs), sigAvail)
	sigStart := view.Top()
	sigRendered := 0
	for i := sigStart; i < len(sigs); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := sigs[i]
		sigRendered++
		selected := c.Live && i == cur
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := s.Starred(rec)
		gx := c.Screen.DrawStarGutter(r.X+1, y, starred, bg, pal)
		sIcon, colName := s.Style(rec.Kind)
		x := c.Screen.DrawBadge(gx, y, r.X+r.W, sIcon+" "+strings.ToUpper(rec.Kind), pal.Bg, pal.SemanticColor(colName), true) + 1
		x = c.Screen.DrawTruncated(x, y, 22, s.TaskTitle(rec.StringProp("taskId")), pal.Accent, bg, 0) + 1
		titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
		x = c.Screen.DrawTruncated(x, y, max(8, r.X+r.W-x-12), rec.Title(), titleFG, bg, titleAttr)
		c.Screen.DrawText(r.X+r.W-11, y, 11, rec.StringProp("status"), pal.SemanticColor(rec.StringProp("status")), bg, 0)
		y++
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y, sigStart, sigRendered, len(sigs), pal, pal.Bg)
}

func scopeChipColor(sc domain.ScopeSpec, pal render.Palette) vt.Color {
	col := pal.SemanticColor(sc.Color)
	if sc.Color == "" || col == pal.TextDim || col == pal.Focus || col == pal.FocusBg {
		col = pal.Violet
	}
	if col == pal.Focus || col == pal.FocusBg {
		col = pal.Cyan
	}
	return col
}

func drawScopeChip(scr *render.Screen, x, y, maxX int, sc domain.ScopeSpec, pal render.Palette) int {
	icon := sc.Icon
	if icon == "" {
		icon = domain.DefaultScopeIcon
	}
	title := render.Truncate(sc.Title, 20)
	if title == "" {
		title = sc.ID
	}
	return scr.DrawBadge(x, y, maxX, icon+" "+title, pal.Bg, scopeChipColor(sc, pal), true) + 1
}
