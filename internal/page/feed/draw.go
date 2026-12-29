package feed

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/questions"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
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
			p.signalsHost.Reset()
			return
		}
		if !replying {
			p.signalsHost.Do(page.Settle{W: contentW, H: max(4, in.H-yOff), Scrolloff: in.Scrolloff}, s)
			p.signalsHost.Do(page.Select{Index: clamp(p.cursor, len(sigs))}, s)
		}
		return
	}

	if questions.UnreadDecisionCount(s) > 0 && yOff+2 < in.H {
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
	columns := feedLayoutMode(s) == "columns"
	cardBoxW := ComputeRowCols(3, yOff, contentW, 6).Card.W
	first := min(p.scroll, curIdx)
	for first < curIdx {
		used := 0
		for i := first; i <= curIdx; i++ {
			used += p.rowHeight(turns[i], columns, cardBoxW, contentW, availH, s) + 1
		}
		if used <= availH {
			break
		}
		first++
	}
	used := 0
	lastVis := first
	for i := first; i < len(turns); i++ {
		h := p.rowHeight(turns[i], columns, cardBoxW, contentW, availH, s)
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
	if c.Area.W < 30 || c.Area.H < 12 {
		return
	}
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func (p *Page) readPage(s page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field { return p.filterBarValues(s) }}
}

func (p *Page) filterBarValues(s page.Snapshot) []value.Field {
	maxX, fx, lastEnd := max(24, p.lastW-6), 6, 6
	fitChip := func(label string) bool {
		if w := runewidth.StringWidth(" " + label + " "); fx+w <= maxX {
			fx, lastEnd = fx+w+1, fx+w
			return true
		}
		fx++
		return false
	}
	var scopePill, scopeTone, searchPill string
	if sc, ok := page.ActiveScope(s); ok {
		lbl := cmp.Or(sc.Icon, domain.DefaultScopeIcon) + " " + cmp.Or(render.Truncate(sc.Title, 20), sc.ID)
		if fitChip(lbl) {
			scopePill, scopeTone = " "+lbl+" ", scopeChipTone(sc)
		}
	}
	sigLabel := fmt.Sprintf("Q Signals (%d)", len(p.signalRecords(s)))
	cUnread, cStarred, cActive := fitChip("F u Unread"), fitChip("F s Starred"), fitChip("F w Active")
	cLive, cTask, cSignals := fitChip("F l Live"), fitChip("F k Task"), fitChip(sigLabel)
	if sq := strings.TrimSpace(s.Search()); sq != "" {
		if lbl := "/ " + render.Truncate(sq, 16); fitChip(lbl) {
			searchPill = " " + lbl + " "
		}
	}
	hint, hintGap := "", 0
	if maxX-(fx+1) > 0 {
		hintGap, hint = max(0, (fx+1)-lastEnd), "F 0 clear · f cycle view · h/l turns · * star"
	}
	return []value.Field{
		declarative.Text("scopePill", scopePill), declarative.Text("scopeTone", scopeTone),
		declarative.Flag("cUnread", cUnread), declarative.Flag("unread", p.unreadOnly),
		declarative.Flag("cStarred", cStarred), declarative.Flag("starred", p.starredOnly),
		declarative.Flag("cActive", cActive), declarative.Flag("active", p.activeOnly),
		declarative.Flag("cLive", cLive), declarative.Flag("liveOn", p.isLiveOnly(s)),
		declarative.Flag("cTask", cTask), declarative.Flag("task", p.taskOnly),
		declarative.Flag("cSignals", cSignals), declarative.Flag("signals", p.signalsView),
		declarative.Text("sigPill", " "+sigLabel+" "), declarative.Text("searchPill", searchPill),
		value.Field{Name: "hintGap", Value: value.IntOf(hintGap)}, declarative.Text("hint", hint),
	}
}

func scopeChipTone(sc domain.ScopeSpec) string {
	if t := strings.ToLower(strings.TrimSpace(sc.Color)); t != "" && t != "focus" && t != "focusbg" {
		return t
	}
	return "violet"
}

func (p *Page) composerProjectLabel(s page.Snapshot) string {
	if p.composer.ProjectCleared() {
		return "none"
	}
	if pid := p.composer.Project(); pid != "" {
		return projectTitle(s, pid)
	}
	if tid := p.composer.Task(); tid != "" {
		if rec, ok := s.Record(domain.Ref{Kind: "task", ID: tid}); ok {
			if mark := s.ProjectMark(rec); mark.Assigned && mark.Title != "" {
				return mark.Title
			}
		}
	}
	if pid := page.DefaultProjectID(s); pid != "" {
		return projectTitle(s, pid)
	}
	return "auto"
}

func projectTitle(s page.Snapshot, id string) string {
	rec, _ := s.Record(domain.Ref{Kind: "project", ID: id})
	return cmp.Or(rec.Title(), id)
}

func (p *Page) composerCwdLabel(s page.Snapshot) string {
	cwd := p.composer.Cwd()
	if cwd == "" {
		if tid := p.composer.Task(); tid != "" {
			if rec, ok := s.Record(domain.Ref{Kind: "task", ID: tid}); ok {
				cwd = strings.TrimSpace(rec.StringProp("cwd"))
			}
		}
	}
	if cwd == "" {
		return "auto"
	}
	base := filepath.Base(filepath.Clean(cwd))
	if base == "" || base == "." {
		return cwd
	}
	return base
}

func (p *Page) paintBody(at declarative.Place) {
	c, s, pal, r := at.Canvas, at.Snapshot, at.Canvas.Palette, at.Rect
	_, replying := s.Replying()
	compH := p.composer.Draw(page.Canvas{Screen: c.Screen, Area: r, Palette: pal, Live: c.Live}, composer.Info{
		Typing: c.Live && p.composing, Compact: replying, Snapshot: s,
		TaskLabel: s.TaskTitle(p.composer.Task()), TargetLabel: s.PaneTitle(p.composer.Target()),
		ProfileLabel: p.activeProfile(s).Title(), ProjectLabel: p.composerProjectLabel(s), CwdLabel: p.composerCwdLabel(s),
	})
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: r.Y, W: r.W, H: compH}, Scope: "page", Kind: "composer"})
	y := r.Y + compH + 1
	if (r.Y+r.H)-y <= 0 {
		return
	}
	sub := c
	sub.Area = render.Rect{X: r.X, Y: y, W: r.W, H: (r.Y + r.H) - y}
	if p.signalsView {
		p.signalsHost.Draw(sub, s)
		return
	}
	if openQ := questions.UnreadDecisionCount(s); openQ > 0 && y+2 < r.Y+r.H {
		c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Bg, pal.RunningBg, 0)
		c.Screen.DrawTruncated(r.X+1, y, r.W-2, fmt.Sprintf("? %d open agent question(s) waiting on you — press g q for Questions (batch answer) · Q signals", openQ), pal.Amber, pal.RunningBg, vt.AttrBold)
		sub.Area = render.Rect{X: r.X, Y: y + 2, W: r.W, H: max(0, (r.Y+r.H)-(y+2))}
	}
	p.turnsHost.Draw(sub, s)
}

func (p *Page) readTurns(s page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{declarative.Flag("emptyTurns", len(p.filteredTurns(s)) == 0)}
	}}
}

func (p *Page) readSignals(s page.Snapshot) declarative.Reading {
	sigs := p.signalRecords(s)
	p.sigData = sigs
	lines := make([]declarative.Line, len(sigs))
	for i, rec := range sigs {
		rec := rec
		lines[i] = declarative.Line{
			Key: rec.Ref().String(), Record: rec,
			Values: func() []value.Field {
				sIcon, colName := s.Style(rec.Kind)
				st := rec.StringProp("status")
				return []value.Field{
					declarative.Flag("starred", s.Starred(rec)),
					declarative.Text("kindPill", " "+sIcon+" "+strings.ToUpper(rec.Kind)+" "),
					declarative.Text("kindTone", strings.ToLower(strings.TrimSpace(colName))),
					declarative.Text("taskTitle", render.Truncate(s.TaskTitle(rec.StringProp("taskId")), 22)),
					declarative.Text("title", rec.Title()), declarative.Toned("status", st, st),
				}
			},
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{declarative.Text("sigHead", fmt.Sprintf("CAPTURED SIGNALS, QUESTIONS & ARTIFACTS (%d) — a answer · o open · D diff · c copy · Q back to turns", len(sigs)))}
		},
	}
}

func (p *Page) paintSignalHit(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.sigData) {
		at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "page", Kind: "card", ID: p.sigData[at.Line].ID, Index: at.Line})
	}
}

func (p *Page) paintCards(at declarative.Place) {
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	padX, y, contentW, bottom := at.Rect.X, at.Rect.Y, at.Rect.W, at.Rect.Y+at.Rect.H
	turns := p.filteredTurns(s)
	if len(turns) == 0 {
		return
	}
	curIdx := clamp(p.cursor, len(turns))
	availH := bottom - y
	columns := feedLayoutMode(s) == "columns"
	cardBoxW := ComputeRowCols(padX, y, contentW, 6).Card.W
	height := func(i int) int {
		return p.rowHeight(turns[i], columns, cardBoxW, contentW, availH, s)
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
			cardH, dotRows := p.measureColumnRow(tr, cardBoxW, s)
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
			p.drawColumnRow(c, i, padX, y, contentW, cardH, dotRows, tr, selected, s)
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
		promptLines, respLines, cardH, dotRows := p.measureStackedCard(tr, contentW, availH, s)
		room := bottom - y
		if i == curIdx {
			room = min(room, maxCurH)
		}
		if cardH > room {
			if i == curIdx && (room >= 5 || replyH > 0) {
				cardH = room
			} else {
				break
			}
		}

		drawnDotRows := dotRows
		if cardH-drawnDotRows < 4 {
			drawnDotRows = max(0, cardH-4)
		}
		boxH := cardH - drawnDotRows
		if maxResp := max(0, boxH-3-len(promptLines)); len(respLines) > maxResp {
			if expanded {
				respLines = respLines[len(respLines)-maxResp:]
			} else {
				respLines = respLines[:maxResp]
			}
		}

		hasLeft, hasRight := p.turnPeekSides(tr, s)
		fullBox := render.Rect{X: padX, Y: y, W: contentW, H: boxH}
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX, Y: y, W: contentW, H: cardH},
			Scope: "page",
			Kind:  "card",
			ID:    cardPaneID(tr),
			Index: i,
		})
		mainBox, drawLeft, drawRight := cardMainRect(fullBox, hasLeft, hasRight)
		if drawLeft {
			drawPeekEdge(c.Screen, fullBox.X, fullBox.Y, fullBox.H, true, pal)
		}
		if drawRight {
			drawPeekEdge(c.Screen, fullBox.X+fullBox.W-2, fullBox.Y, fullBox.H, false, pal)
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

		c.Screen.DrawBox(mainBox, border, bg, true)
		if selected {
			for ry := mainBox.Y + 1; ry < mainBox.Y+mainBox.H-1; ry++ {
				c.Screen.SetCell(mainBox.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}

		ix := mainBox.X + 2
		iw := max(10, mainBox.W-4)
		maxX := mainBox.X + mainBox.W - 2
		hx := ix
		foldGlyph := "▸"
		if expanded {
			foldGlyph = "▾"
		}
		hx = c.Screen.DrawText(hx, mainBox.Y+1, 2, foldGlyph, pal.Muted, bg, 0)
		dot := "○"
		if tr.BoolProp("unread") || status == "running" || status == "working" || status == "needs_input" {
			dot = "●"
		}
		hx = c.Screen.DrawText(hx, mainBox.Y+1, 2, dot, pal.SemanticColor(status), bg, vt.AttrBold)

		taskLbl := s.TaskTitle(effectiveTurnTaskID(tr, s))
		if taskLbl != "" {
			hx = c.Screen.DrawTruncated(hx, mainBox.Y+1, 28, "◆ "+taskLbl, pal.Text, bg, vt.AttrBold) + 2
		}
		if pTitle := s.PaneTitle(tr.StringProp("paneId")); pTitle != "" {
			hx = c.Screen.DrawTruncated(hx, mainBox.Y+1, 20, "▸ "+pTitle, pal.Cyan, bg, 0) + 2
		}
		statusLabel := strings.ToUpper(status)
		hx = c.Screen.DrawBadge(hx, mainBox.Y+1, maxX, statusLabel, pal.Bg, pal.SemanticColor(status), true) + 1
		if pTurns, pOff := p.paneTurns(tr, s); len(pTurns) > 1 {
			pager := fmt.Sprintf("‹%d/%d›", len(pTurns)-pOff, len(pTurns))
			if hx+len(pager)+1 < maxX {
				hx = c.Screen.DrawText(hx, mainBox.Y+1, len(pager), pager, pal.Cyan, bg, vt.AttrBold) + 1
			}
		}

		arts := s.Artifacts(tr.StringProp("paneId"), tr.StringProp("taskId"))
		if len(arts) > 0 && hx < maxX-22 {
			hx = c.Screen.DrawText(hx, mainBox.Y+1, 20, fmt.Sprintf("▤ %d artifacts (V)", len(arts)), pal.Emerald, bg, vt.AttrBold)
		}

		hint := "space expand · v pane"
		if expanded {
			hint = "space collapse · v pane"
		}
		if len(hint)+2 < mainBox.W-(hx-mainBox.X) {
			c.Screen.DrawText(maxX-len(hint), mainBox.Y+1, len(hint), hint, pal.Muted, bg, 0)
		}

		rowY := mainBox.Y + 2
		contentBottom := mainBox.Y + mainBox.H - 1
		for _, pl := range promptLines {
			if rowY >= contentBottom {
				break
			}
			c.Screen.DrawTruncated(ix, rowY, iw, pl, pal.Text, bg, vt.AttrBold)
			rowY++
		}
		for li, line := range respLines {
			if rowY >= contentBottom {
				break
			}
			prefix := "  "
			if li == 0 {
				prefix = "└ "
			}
			c.Screen.DrawTruncated(ix, rowY, iw, prefix+line, pal.TextDim, bg, 0)
			rowY++
		}

		drawCardDots(c, mainBox, y+boxH, mainBox.W, drawnDotRows, tr, selected, s)
		y += cardH
		if i == curIdx {
			replyBox.Y = y
			y += c.Inset.Draw(thread, replyBox)
		}
		y++
	}
}

const peekEdgeReserve = 3 // 2 cells peeking card edge + 1 cell gap

func (p *Page) turnPeekSides(tr domain.Record, s page.Snapshot) (hasLeft, hasRight bool) {
	pTurns, pOff := p.paneTurns(tr, s)
	if len(pTurns) <= 1 {
		return false, false
	}
	return pOff < len(pTurns)-1, pOff > 0
}

func cardMainRect(box render.Rect, hasLeft, hasRight bool) (main render.Rect, drawLeft, drawRight bool) {
	main = box
	const minMainW = 14
	if hasLeft && main.W-peekEdgeReserve >= minMainW {
		main.X += peekEdgeReserve
		main.W -= peekEdgeReserve
		drawLeft = true
	}
	if hasRight && main.W-peekEdgeReserve >= minMainW {
		main.W -= peekEdgeReserve
		drawRight = true
	}
	return main, drawLeft, drawRight
}

func drawPeekEdge(scr *render.Screen, x, y, h int, left bool, pal render.Palette) {
	if h < 3 {
		return
	}
	top, bot, glyph, barX, chX := '╭', '╰', '›', x, x+1
	if left {
		top, bot, glyph, barX, chX = '╮', '╯', '‹', x+1, x
	}
	scr.SetCell(chX, y, vt.Cell{Rune: '─', FG: pal.Border, BG: pal.Surface, Width: 1})
	scr.SetCell(barX, y, vt.Cell{Rune: top, FG: pal.Border, BG: pal.Surface, Width: 1})
	mid := y + h/2
	for ry := y + 1; ry < y+h-1; ry++ {
		ch := ' '
		if h >= 4 && ry == mid {
			ch = glyph
		}
		scr.SetCell(chX, ry, vt.Cell{Rune: ch, FG: pal.Muted, BG: pal.Surface, Width: 1})
		scr.SetCell(barX, ry, vt.Cell{Rune: '│', FG: pal.Border, BG: pal.Surface, Width: 1})
	}
	scr.SetCell(chX, y+h-1, vt.Cell{Rune: '─', FG: pal.Border, BG: pal.Surface, Width: 1})
	scr.SetCell(barX, y+h-1, vt.Cell{Rune: bot, FG: pal.Border, BG: pal.Surface, Width: 1})
}

func (p *Page) rowHeight(tr domain.Record, columns bool, cardBoxW, contentW, availH int, s page.Snapshot) int {
	if columns {
		h, _ := p.measureColumnRow(tr, cardBoxW, s)
		return h
	}
	_, _, h, _ := p.measureStackedCard(tr, contentW, availH, s)
	return h
}

func (p *Page) measureColumnRow(tr domain.Record, cardBoxW int, s page.Snapshot) (cardH int, dotRows int) {
	dotRows = dotstrip.RecordRows(tr, s)
	hasLeft, hasRight := p.turnPeekSides(tr, s)
	mainBox, _, _ := cardMainRect(render.Rect{W: cardBoxW}, hasLeft, hasRight)
	cardInnerW := max(10, mainBox.W-4)
	var boxH int
	switch p.cardViewMode(tr) {
	case viewTurns:
		boxH = 9
	default:
		promptLines, respLines := cardPreviewLines(tr, cardInnerW, s)
		tagRow := 0
		if len(tr.Tags()) > 0 {
			tagRow = 1
		}
		boxH = 3 + max(1, len(promptLines)+len(respLines)) + tagRow
		if boxH < 6 {
			boxH = 6
		}
	}
	return boxH + dotRows, dotRows
}

func (p *Page) measureStackedCard(tr domain.Record, contentW, availH int, s page.Snapshot) (promptLines []string, respLines []string, cardH, dotRows int) {
	dotRows = dotstrip.RecordRows(tr, s)
	hasLeft, hasRight := p.turnPeekSides(tr, s)
	mainBox, _, _ := cardMainRect(render.Rect{W: contentW}, hasLeft, hasRight)
	innerW := max(14, mainBox.W-4)
	expanded := p.expanded[tr.ID]

	if expanded {
		maxRespLines := max(12, availH-dotRows-6)
		prompt := tr.StringProp("prompt")
		promptLines = wrapText(prompt, innerW)
		if len(promptLines) > 4 {
			promptLines = promptLines[:4]
		}
		rawLines := splitNonEmpty(domain.AnswerWithNote(tr))
		if len(rawLines) == 0 {
			if pid := tr.StringProp("paneId"); pid != "" {
				if liveTail := s.RecentLines(pid, max(3, maxRespLines)); len(liveTail) > 0 {
					rawLines = liveTail
				}
			}
		}
		for _, l := range rawLines {
			respLines = append(respLines, wrapText(l, innerW-2)...)
		}
		if len(respLines) > maxRespLines && domain.AnswerFromAgent(tr) {
			// A whole answer is read from its beginning; the opened card has the rest.
			respLines = append(respLines[:maxRespLines-1], "…")
		}
		if len(respLines) > maxRespLines {
			respLines = respLines[len(respLines)-maxRespLines:]
		}
		boxH := max(5, 3+max(1, len(promptLines)+len(respLines)))
		return promptLines, respLines, boxH + dotRows, dotRows
	}

	promptLines, respLines = cardPreviewLines(tr, innerW, s)
	boxH := max(5, 3+max(1, len(promptLines)+len(respLines)))
	return promptLines, respLines, boxH + dotRows, dotRows
}

func (p *Page) drawColumnRow(c page.Canvas, rowIdx, x, y, totalW, cardH, dotRows int, tr domain.Record, selected bool, s page.Snapshot) {
	drawnDotRows := dotRows
	if cardH-drawnDotRows < 4 {
		drawnDotRows = max(0, cardH-4)
	}
	boxH := cardH - drawnDotRows
	cols := ComputeRowCols(x, y, totalW, boxH)
	viewMode := p.cardViewMode(tr)

	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: x, Y: y, W: totalW, H: cardH},
		Scope: "page",
		Kind:  "card",
		ID:    cardPaneID(tr),
		Index: rowIdx,
	})

	effCol, effExtraIdx := colPrimary, -1
	if selected {
		effCol, effExtraIdx, _ = p.effectiveSideFocus(tr, s)
	}

	p.drawGutter(c, cols.Gutter, tr, selected, viewMode, s)

	primaryFocused := selected && effCol == colPrimary
	mainBox := p.drawPrimaryCard(c, cols.Card, tr, primaryFocused, viewMode, s)
	c.Screen.MarkRecord(tr, render.Rect{X: mainBox.X + 1, Y: mainBox.Y + 1, W: mainBox.W - 2, H: 1})

	primaryShell, extraPanes := p.childPanes(tr.StringProp("paneId"), s)
	if primaryShell != nil && cols.Shell.W >= 18 {
		shellFocused := selected && effCol == colShell
		drawSideShellCard(c, cols.Shell, *primaryShell, shellFocused, 1+len(extraPanes))
		c.Screen.MarkRecord(*primaryShell, render.Rect{X: cols.Shell.X + 1, Y: cols.Shell.Y + 1, W: cols.Shell.W - 2, H: 1})
		c.Screen.AddHit(render.HitZone{
			Rect:  cols.Shell,
			Scope: "page",
			Kind:  "side_card",
			ID:    primaryShell.ID,
			Index: rowIdx,
			Sub:   -1,
		})
	}
	if len(extraPanes) > 0 && cols.Extra.W >= 4 {
		extraFocusIdx := -1
		if selected && effCol == colExtra {
			extraFocusIdx = effExtraIdx
		}
		drawExtraSidePaneDots(c.Screen, cols.Extra, extraPanes, extraFocusIdx, c.Palette)
		c.Screen.AddHit(render.HitZone{
			Rect:  cols.Extra,
			Scope: "page",
			Kind:  "side_card",
			ID:    extraPanes[0].ID,
			Index: rowIdx,
			Sub:   0,
		})
	}

	drawCardDots(c, mainBox, y+boxH, max(mainBox.W, totalW-(mainBox.X-x)), drawnDotRows, tr, selected, s)
}

// drawCardDots paints the dots of a turn in rows lines from y on, below its card. The line
// about the focused dot is detailW wide.
func drawCardDots(c page.Canvas, card render.Rect, y, detailW, rows int, tr domain.Record, selected bool, s page.Snapshot) {
	pal := c.Palette
	hasDetail := rows >= 2 && dotstrip.HoldsFocus(tr, s)
	if hasDetail {
		rows--
	}
	y += dotstrip.DrawRecordStrip(c.Screen, card.X, y, card.W, rows, tr, pal.Bg, pal, s)
	if !hasDetail {
		return
	}
	if dot, ok := s.FocusedDot(); ok {
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: card.X, Y: y, W: detailW, H: 1}, ' ', pal.Text, bg, 0)
		render.DrawDotDetail(c.Screen, card.X+1, y, detailW-2, dot, pal, bg)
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

func (p *Page) drawPrimaryCard(c page.Canvas, box render.Rect, tr domain.Record, selected bool, viewMode int, s page.Snapshot) render.Rect {
	pal := c.Palette
	hasLeft, hasRight := p.turnPeekSides(tr, s)
	mainBox, drawLeft, drawRight := cardMainRect(box, hasLeft, hasRight)
	if drawLeft {
		drawPeekEdge(c.Screen, box.X, box.Y, box.H, true, pal)
	}
	if drawRight {
		drawPeekEdge(c.Screen, box.X+box.W-2, box.Y, box.H, false, pal)
	}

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
	c.Screen.DrawBox(mainBox, border, bg, true)
	if selected {
		for ry := mainBox.Y + 1; ry < mainBox.Y+mainBox.H-1; ry++ {
			c.Screen.SetCell(mainBox.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}

	ix := mainBox.X + 2
	iw := max(8, mainBox.W-4)
	maxX := mainBox.X + mainBox.W - 2
	hx := ix

	viewHint := "f " + collapsedViewShort(viewMode)
	rightEnd := maxX
	if rightEnd-len(viewHint) > hx {
		rightEnd -= len(viewHint)
		c.Screen.DrawText(rightEnd, mainBox.Y+1, len(viewHint), viewHint, pal.Muted, bg, 0)
		rightEnd--
	}
	if pTurns, pOff := p.paneTurns(tr, s); len(pTurns) > 1 {
		pager := fmt.Sprintf("‹%d/%d›", len(pTurns)-pOff, len(pTurns))
		if rightEnd-len(pager) > hx+8 {
			rightEnd -= len(pager)
			c.Screen.DrawText(rightEnd, mainBox.Y+1, len(pager), pager, pal.Cyan, bg, vt.AttrBold)
			rightEnd--
		}
	}
	if taskLbl := s.TaskTitle(effectiveTurnTaskID(tr, s)); taskLbl != "" {
		hx = c.Screen.DrawTruncated(hx, mainBox.Y+1, min(iw/2, max(6, rightEnd-hx)), "◆ "+taskLbl, pal.Amber, bg, vt.AttrBold) + 1
	}
	if pTitle := s.PaneTitle(tr.StringProp("paneId")); pTitle != "" && hx < rightEnd-4 {
		c.Screen.DrawTruncated(hx, mainBox.Y+1, max(4, rightEnd-hx), "▸ "+pTitle, pal.Cyan, bg, 0)
	}

	contentTop := mainBox.Y + 2
	contentBottom := mainBox.Y + mainBox.H - 1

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
			ln.draw(c.Screen, ix, contentTop+row, iw, bg, pal)
		}
	default:
		rowY := contentTop
		promptLines, respLines := cardPreviewLines(tr, iw, s)
		tags := tr.Tags()
		tagReserve := 0
		if len(tags) > 0 && contentBottom-contentTop >= 2 {
			tagReserve = 1
		}
		textBottom := contentBottom - tagReserve
		for _, pl := range promptLines {
			if rowY >= textBottom {
				break
			}
			c.Screen.DrawTruncated(ix, rowY, iw, pl, pal.Text, bg, vt.AttrBold)
			rowY++
		}
		for li, rl := range respLines {
			if rowY >= textBottom {
				break
			}
			prefix := "  "
			if li == 0 {
				prefix = "└ "
			}
			c.Screen.DrawTruncated(ix, rowY, iw, prefix+rl, pal.TextDim, bg, 0)
			rowY++
		}
		if len(tags) > 0 && rowY < contentBottom {
			drawTagChips(c.Screen, ix, rowY, maxX, tags, pal, s)
		}
	}

	return mainBox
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
		MaxDots:  max(1, innerW),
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
