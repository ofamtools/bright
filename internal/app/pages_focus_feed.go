package app

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

// drawFocusPage renders the task-anchored executive dashboard.
func (a *App) drawFocusPage(r render.Rect, pal render.Palette) {
	if r.W < 20 || r.H < 10 {
		return
	}
	padX := r.X + 4
	contentW := r.W - 8
	if contentW > 100 {
		padX = r.X + (r.W-100)/2
		contentW = 100
	}
	y := r.Y + 1

	a.screen.DrawText(padX, y, contentW, greetingForNow(), pal.Text, pal.Bg, vt.AttrBold)
	y++
	sub := fmt.Sprintf("bright · %s · %d tasks · %d live panes · %d open questions",
		time.Now().Format("Monday, 2 January"), len(a.ui.cache.tasks), len(a.mux.List()), a.openAgentQuestionCount())
	a.screen.DrawText(padX, y, contentW, sub, pal.Muted, pal.Bg, vt.AttrItalic)
	y += 2

	items := a.focusItems()
	curIdx := clampIdx(a.ui.focusIdx, len(items))
	focusAvail := max(1, (r.Y+r.H-4)-y)
	focusStart := a.computeVariableScrollWindow("focus_page", curIdx, len(items), focusAvail, func(i, st int) int {
		if i == st {
			return 3 // section header + rule + row
		}
		if items[i].section != items[i-1].section {
			return 4 // blank spacer + section header + rule + row
		}
		return 1
	})
	lastSection := ""
	focusRendered := 0

	for i := focusStart; i < len(items); i++ {
		it := items[i]
		if y >= r.Y+r.H-4 {
			break
		}
		if it.section != lastSection {
			if lastSection != "" {
				y++
			}
			if y+2 >= r.Y+r.H-4 {
				break
			}
			hdrCol := pal.Blue
			if it.section == "NEEDS YOUR INPUT" {
				hdrCol = pal.Amber
			}
			a.screen.DrawText(padX, y, contentW, it.section, hdrCol, pal.Bg, vt.AttrBold)
			y++
			a.screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastSection = it.section
		}
		focusRendered++

		selected := !a.ui.tasksDrawerFocus && i == curIdx
		rowBG := pal.Bg
		if selected {
			rowBG = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, rowBG, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}

		rec := it.record
		nIcon, nCol, _ := a.nounStyle(rec.Kind, pal)
		switch it.section {
		case "NEEDS YOUR INPUT":
			a.screen.DrawText(padX+1, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			lbl := a.taskTitleByID(rec.StringProp("taskId"))
			if lbl == "" {
				lbl = rec.StringProp("paneId")
			}
			a.screen.DrawTruncated(padX+3, y, 22, lbl, pal.Cyan, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+26, y, contentW-45, rec.Title(), pal.Text, rowBG, 0)
			a.screen.DrawText(padX+contentW-18, y, 18, "enter group · a Q", pal.Amber, rowBG, vt.AttrBold)

		case "RECENT PROMPTS":
			// Lead with Task title or Pane name (not harness/model!)
			st := rec.StringProp("status")
			a.screen.DrawText(padX+1, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			anchor := a.taskTitleByID(rec.StringProp("taskId"))
			if pTitle := a.paneTitleByID(rec.StringProp("paneId")); pTitle != "" {
				if anchor == "" {
					anchor = pTitle
				}
			}
			if anchor == "" {
				anchor = "Unassigned"
			}
			a.screen.DrawTruncated(padX+3, y, 24, anchor, pal.Accent, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+28, y, contentW-42, rec.StringProp("prompt"), pal.Text, rowBG, 0)
			a.screen.DrawText(padX+contentW-12, y, 12, st, pal.SemanticColor(st), rowBG, vt.AttrBold)

		case "RECENT TASKS":
			st := rec.StringProp("status")
			fg := pal.Text
			if st == "done" {
				fg = pal.Muted
			}
			a.screen.DrawText(padX+1, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+4, y, contentW-20, rec.Title(), fg, rowBG, 0)
			a.screen.DrawText(padX+contentW-14, y, 14, st, pal.SemanticColor(st), rowBG, 0)

		case "LIVE PANES":
			st := rec.StringProp("runStatus")
			a.screen.DrawText(padX+1, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+4, y, 24, rec.Title(), pal.Text, rowBG, vt.AttrBold)
			taskLbl := a.taskTitleByID(rec.StringProp("taskId"))
			if taskLbl != "" {
				tIcon, _, _ := a.nounStyle("task", pal)
				taskLbl = tIcon + " " + taskLbl
			} else {
				taskLbl = rec.StringProp("harness")
			}
			a.screen.DrawTruncated(padX+30, y, contentW-46, taskLbl, pal.Muted, rowBG, 0)
			a.screen.DrawText(padX+contentW-14, y, 14, st, pal.SemanticColor(st), rowBG, vt.AttrBold)

		default: // ARTIFACTS & CONTEXT (document, pr, snippet, link, slack_message, video)
			a.screen.DrawText(padX+1, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			a.screen.DrawText(padX+3, y, 12, rec.Kind, nCol, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+16, y, contentW-37, rec.Title(), pal.Text, rowBG, 0)
			tLbl := a.taskTitleByID(rec.StringProp("taskId"))
			a.screen.DrawTruncated(padX+contentW-20, y, 20, tLbl, pal.Muted, rowBG, 0)
		}
		y++
	}
	a.drawScrollBadge(padX+contentW, r.Y+1, focusStart, focusRendered, len(items), pal, pal.Bg)

	if y+3 < r.Y+r.H {
		y++
		a.screen.DrawText(padX, y, contentW, "QUICK JUMP  (g1..g8 · g q questions · alt+1..8 · [ ] · g p pomodoro)", pal.Blue, pal.Bg, vt.AttrBold)
		y++
		qx := padX
		for _, p := range pageOrder {
			qx = a.screen.DrawText(qx, y, 4, "g"+p.num+" ", pal.Accent, pal.Bg, vt.AttrBold)
			qx = a.screen.DrawText(qx, y, 12, p.label+"  ", pal.TextDim, pal.Bg, 0)
		}
	}
}

// drawFeedPage renders the Task-First Multi-Agent Feed with multi-facet filter controls,
// configurable Model/Profile selector, and captured Signals/Questions/Artifacts view.
func (a *App) drawFeedPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 12 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	// Multi-facet toggleable filter strip (data-driven F-chords — zero clash with minor.turn S/U/f!)
	a.screen.DrawText(padX, y, 6, "Feed", pal.Text, pal.Bg, vt.AttrBold)
	fx := padX + 6
	fx = a.drawFilterChip(fx, y, padX+contentW, "F u Unread", a.ui.feedUnreadOnly, pal)
	fx = a.drawFilterChip(fx, y, padX+contentW, "F s Starred", a.ui.feedStarredOnly, pal)
	fx = a.drawFilterChip(fx, y, padX+contentW, "F w Active", a.ui.feedActiveOnly, pal)
	fx = a.drawFilterChip(fx, y, padX+contentW, "F k Task", a.ui.feedTaskOnly, pal)
	qLabel := fmt.Sprintf("Q Signals (%d)", len(a.feedSignalRecords()))
	fx = a.drawFilterChip(fx, y, padX+contentW, qLabel, a.ui.feedSignalsView, pal)
	if sq := strings.TrimSpace(a.ui.searchBuf.String()); sq != "" {
		fx = a.drawFilterChip(fx, y, padX+contentW, "/ "+truncateTitle(sq, 16), true, pal)
	}
	a.screen.DrawText(fx+1, y, max(0, padX+contentW-fx-1), "F 0 clear · f cycle view · h/l turns · * star", pal.Muted, pal.Bg, 0)
	y += 2

	// Embedded Vim-modal Task-Anchored Prompt Composer Box
	// Task-Anchored Multi-Line Prompt Composer (auto-grows up to 6 lines so long prompts are never clipped)
	compText := a.ui.composerBuf.String()
	textW := max(contentW-4, 16)
	wrapped, curRow, curCol := wrapComposerText(compText, a.ui.composerBuf.Cursor(), textW)
	visLines := len(wrapped)
	if visLines < 1 {
		visLines = 1
	}
	if visLines > 6 {
		visLines = 6
	}
	compH := visLines + 4 // border top + header row + visLines + pills row + border bottom
	compRect := render.Rect{X: padX, Y: y, W: contentW, H: compH}
	borderCol := pal.Border
	modeBadgeBG := pal.SurfaceHi
	modeBadgeFG := pal.Cyan
	modeLabel := "NORMAL"
	if a.ui.majorMode == "insert" && !a.ui.taskEditing {
		borderCol = pal.Focus
		modeBadgeBG = pal.Focus
		modeBadgeFG = pal.Bg
		modeLabel = "INSERT · FOCUSED"
	}
	a.screen.DrawBox(compRect, borderCol, pal.Surface, true)
	hx := a.screen.DrawBadge(padX+2, y+1, padX+contentW-2, modeLabel, modeBadgeFG, modeBadgeBG, true) + 1
	hintText := "enter send · alt+enter newline · ctrl+p history · ctrl+_ undo"
	if compText != "" {
		hintText = fmt.Sprintf("%d chars · draft auto-saved · %s", len([]rune(compText)), hintText)
	}
	a.screen.DrawTruncated(hx, y+1, padX+contentW-2-hx, hintText, pal.Muted, pal.Surface, 0)

	// Render wrapped composer lines (scrolling to keep cursor row visible)
	scrollRow := 0
	if curRow >= visLines {
		scrollRow = curRow - visLines + 1
	}
	if compText == "" {
		a.screen.DrawTruncated(padX+2, y+2, textW, "compose prompt (auto-includes task & subtasks) — i insert · enter sends", pal.Muted, pal.Surface, vt.AttrItalic)
		if a.ui.majorMode == "insert" && !a.ui.taskEditing {
			a.screen.SetCursor(padX+2, y+2, true)
		}
	} else {
		for row := 0; row < visLines; row++ {
			idx := scrollRow + row
			if idx >= len(wrapped) {
				break
			}
			a.screen.DrawTruncated(padX+2, y+2+row, textW, wrapped[idx], pal.Text, pal.Surface, 0)
		}
		if a.ui.majorMode == "insert" && !a.ui.taskEditing {
			screenRow := y + 2 + (curRow - scrollRow)
			screenCol := padX + 2 + min(curCol, textW-1)
			a.screen.SetCursor(screenCol, screenRow, true)
		}
	}

	// Task + Target + Model Profile pills row
	pillsY := y + 2 + visLines
	taskPill := a.taskTitleByID(a.ui.composerTaskID)
	if taskPill == "" {
		taskPill = "none"
	}
	if len(taskPill) > 22 {
		taskPill = taskPill[:21] + "…"
	}
	tgt := "New pane"
	tgtBG := pal.Cyan
	if a.ui.composerTgt != "" {
		tgt = a.paneTitleByID(a.ui.composerTgt)
		if len(tgt) > 16 {
			tgt = tgt[:15] + "…"
		}
		tgt = "↩ " + tgt
		tgtBG = pal.Emerald
	}
	prof := a.activeProfile()
	px := padX + 2
	px = a.screen.DrawText(px, pillsY, 8, "p Task ", pal.Amber, pal.Surface, vt.AttrBold)
	px = a.screen.DrawBadge(px, pillsY, padX+contentW-2, taskPill, pal.Bg, pal.Amber, true) + 1
	px = a.screen.DrawText(px, pillsY, 10, "t Target ", pal.Cyan, pal.Surface, vt.AttrBold)
	px = a.screen.DrawBadge(px, pillsY, padX+contentW-2, tgt, pal.Bg, tgtBG, true) + 1
	px = a.screen.DrawText(px, pillsY, 11, "m Profile ", pal.Violet, pal.Surface, vt.AttrBold)
	a.screen.DrawBadge(px, pillsY, padX+contentW-2, prof.Title(), pal.Bg, pal.Violet, true)
	y += compH + 1

	// Signals / Questions / Artifacts View (`Q` toggle)
	if a.ui.feedSignalsView {
		a.drawFeedSignalsList(render.Rect{X: padX, Y: y, W: contentW, H: (r.Y + r.H) - y}, pal)
		return
	}

	// Compact Needs-Your-Input banner at top of Feed whenever an agent has an open question
	if openQ := a.openAgentQuestionCount(); openQ > 0 && y+2 < r.Y+r.H {
		a.screen.FillRect(render.Rect{X: padX, Y: y, W: contentW, H: 1}, ' ', pal.Bg, pal.RunningBg, 0)
		a.screen.DrawTruncated(padX+1, y, contentW-2,
			fmt.Sprintf("? %d open agent question(s) waiting on you — press g q for [8] Questions (batch answer) · Q signals", openQ),
			pal.Amber, pal.RunningBg, vt.AttrBold)
		y += 2
	}

	// Task-First Multi-Agent Turn Cards
	turns := a.filteredTurns()
	curIdx := clampIdx(a.ui.feedIdx, len(turns))
	if len(turns) == 0 {
		a.screen.DrawText(padX, y+1, contentW, "No turns matching current filters. Press i to compose or Q for captured signals.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	if curIdx < a.ui.feedScroll {
		a.ui.feedScroll = curIdx
	}
	availH := (r.Y + r.H) - y
	innerW := contentW - 4
	if innerW < 20 {
		innerW = 20
	}

	if a.feedLayoutMode() == "columns" {
		colSample := computeFeedRowCols(padX, y, contentW, 6)
		cardInnerW := max(14, colSample.card.W-4)
		for a.ui.feedScroll < curIdx {
			used := 0
			for i := a.ui.feedScroll; i <= curIdx; i++ {
				h, _ := a.measureFeedColumnRow(turns[i], cardInnerW)
				used += h + 1
			}
			if used <= availH {
				break
			}
			a.ui.feedScroll++
		}
		for i := a.ui.feedScroll; i < len(turns); i++ {
			tr := turns[i]
			cardH, dotRows := a.measureFeedColumnRow(tr, cardInnerW)
			if y+cardH > r.Y+r.H {
				if i == curIdx && r.Y+r.H-y >= 5 {
					cardH = r.Y + r.H - y
				} else {
					break
				}
			}
			selected := !a.ui.tasksDrawerFocus && i == curIdx
			a.drawFeedColumnRow(padX, y, contentW, cardH, dotRows, tr, selected, pal)
			y += cardH + 1
		}
		return
	}

	for a.ui.feedScroll < curIdx {
		used := 0
		for i := a.ui.feedScroll; i <= curIdx; i++ {
			_, _, h, _ := a.measureFeedCard(turns[i], innerW, availH)
			used += h + 1
		}
		if used <= availH {
			break
		}
		a.ui.feedScroll++
	}

	for i := a.ui.feedScroll; i < len(turns); i++ {
		tr := turns[i]
		expanded := a.ui.feedExpanded[tr.ID]
		promptLines, respLines, cardH, dotRows := a.measureFeedCard(tr, innerW, availH)
		if y+cardH > r.Y+r.H {
			if i == curIdx && r.Y+r.H-y >= 5 {
				cardH = r.Y + r.H - y
				maxResp := cardH - dotRows - 3 - len(promptLines)
				if maxResp < 1 {
					maxResp = 1
				}
				if len(respLines) > maxResp {
					respLines = respLines[len(respLines)-maxResp:]
				}
			} else {
				break
			}
		}

		status := a.effectiveCardStatus(tr)
		selected := !a.ui.tasksDrawerFocus && i == curIdx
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

		a.screen.DrawBox(render.Rect{X: padX, Y: y, W: contentW, H: cardH}, border, bg, true)
		if selected {
			for ry := y + 1; ry < y+cardH-1; ry++ {
				a.screen.SetCell(padX, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}

		// Task-first header: ◆ Task Title · ▸ Pane Name  [STATUS]  (attached artifacts)
		hx := padX + 2
		foldGlyph := "▸"
		if expanded {
			foldGlyph = "▾"
		}
		hx = a.screen.DrawText(hx, y+1, 2, foldGlyph, pal.Muted, bg, 0)
		dot := "○"
		if tr.BoolProp("unread") || status == "running" || status == "working" || status == "needs_input" {
			dot = "●"
		}
		hx = a.screen.DrawText(hx, y+1, 2, dot, pal.SemanticColor(status), bg, vt.AttrBold)

		taskLbl := a.taskTitleByID(tr.StringProp("taskId"))
		if taskLbl != "" {
			hx = a.screen.DrawTruncated(hx, y+1, 28, "◆ "+taskLbl, pal.Text, bg, vt.AttrBold) + 2
		}
		if pTitle := a.paneTitleByID(tr.StringProp("paneId")); pTitle != "" {
			hx = a.screen.DrawTruncated(hx, y+1, 20, "▸ "+pTitle, pal.Cyan, bg, 0) + 2
		}
		statusLabel := strings.ToUpper(status)
		hx = a.screen.DrawBadge(hx, y+1, padX+contentW-2, statusLabel, pal.Bg, pal.SemanticColor(status), true) + 1

		// Inline artifact count summary for this turn's pane/task
		arts := a.artifactsForPaneOrTask(tr.StringProp("paneId"), tr.StringProp("taskId"))
		if len(arts) > 0 && hx < padX+contentW-24 {
			hx = a.screen.DrawText(hx, y+1, 20, fmt.Sprintf("▤ %d artifacts (V)", len(arts)), pal.Emerald, bg, vt.AttrBold)
		}

		hint := "space expand · v pane"
		if expanded {
			hint = "space collapse · v pane"
		}
		if len(hint)+2 < contentW-(hx-padX) {
			a.screen.DrawText(padX+contentW-len(hint)-2, y+1, len(hint), hint, pal.Muted, bg, 0)
		}

		rowY := y + 2
		for _, pl := range promptLines {
			if rowY >= y+cardH-dotRows-1 {
				break
			}
			a.screen.DrawTruncated(padX+2, rowY, innerW, pl, pal.Text, bg, vt.AttrBold)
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
			a.screen.DrawTruncated(padX+2, rowY, innerW, prefix+line, pal.TextDim, bg, 0)
			rowY++
		}

		a.drawInlineDots(padX+2, y+cardH-dotRows-1, innerW, dotRows, tr, bg, pal)
		y += cardH + 1
	}
}

func (a *App) drawFeedSignalsList(r render.Rect, pal render.Palette) {
	sigs := a.feedSignalRecords()
	y := r.Y
	a.screen.DrawText(r.X, y, r.W, fmt.Sprintf("CAPTURED SIGNALS, QUESTIONS & ARTIFACTS (%d) — a answer · o open · D diff · c copy · Q back to turns", len(sigs)), pal.Emerald, pal.Bg, vt.AttrBold)
	y += 2
	if len(sigs) == 0 {
		a.screen.DrawText(r.X, y, r.W, "No captured signals yet. PRs, links, docs, snippets, and agent questions appear here automatically.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	cur := clampIdx(a.ui.feedIdx, len(sigs))
	sigAvail := max(1, (r.Y+r.H-1)-y)
	sigStart := a.computeScrollWindow("feed_signals", cur, len(sigs), sigAvail)
	sigRendered := 0
	for i := sigStart; i < len(sigs); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := sigs[i]
		sigRendered++
		selected := !a.ui.tasksDrawerFocus && i == cur
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		sIcon, badgeCol, _ := a.nounStyle(rec.Kind, pal)
		x := a.screen.DrawBadge(r.X+2, y, r.X+r.W, sIcon+" "+strings.ToUpper(rec.Kind), pal.Bg, badgeCol, true) + 1
		x = a.screen.DrawTruncated(x, y, 22, a.taskTitleByID(rec.StringProp("taskId")), pal.Accent, bg, 0) + 1
		x = a.screen.DrawTruncated(x, y, r.X+r.W-x-12, rec.Title(), pal.Text, bg, vt.AttrBold)
		a.screen.DrawText(r.X+r.W-11, y, 11, rec.StringProp("status"), pal.SemanticColor(rec.StringProp("status")), bg, 0)
		y++
	}
	a.drawScrollBadge(r.X+r.W, r.Y, sigStart, sigRendered, len(sigs), pal, pal.Bg)
}

func (a *App) drawFilterChip(x, y, maxX int, label string, active bool, pal render.Palette) int {
	if active {
		return a.screen.DrawBadge(x, y, maxX, label, pal.Bg, pal.Accent, true) + 1
	}
	return a.screen.DrawBadge(x, y, maxX, label, pal.Muted, pal.Surface, false) + 1
}

func (a *App) measureFeedCard(tr domain.Record, innerW, availH int) (promptLines []string, respLines []string, cardH, dotRows int) {
	dotRows = a.inlineDotRows(tr)
	expanded := a.ui.feedExpanded[tr.ID]
	maxRespLines := 3
	if expanded {
		maxRespLines = availH - dotRows - 6
		if maxRespLines < 12 {
			maxRespLines = 12
		}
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
		if pid := tr.StringProp("paneId"); pid != "" && a.mux != nil {
			fetchN := maxRespLines
			if fetchN < 3 {
				fetchN = 3
			}
			if liveTail, err := a.mux.RecentLines(pid, fetchN); err == nil && len(liveTail) > 0 {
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

	cardH = 3 + len(promptLines) + len(respLines)
	if cardH < 4 {
		cardH = 4
	}
	return promptLines, respLines, cardH + dotRows, dotRows
}

func wrapText(s string, width int) []string {
	if width < 8 || len(s) <= width {
		return []string{s}
	}
	var out []string
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) <= width {
			cur += " " + w
		} else {
			out = append(out, cur)
			cur = w
		}
	}
	out = append(out, cur)
	return out
}

func greetingForNow() string {
	h := time.Now().Hour()
	switch {
	case h < 12:
		return "Good morning"
	case h < 17:
		return "Good afternoon"
	default:
		return "Good evening"
	}
}

func splitNonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, "\n")
	var out []string
	for _, line := range raw {
		if strings.TrimSpace(line) != "" {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

// wrapComposerText wraps a rune buffer into fixed-width lines while computing the
// visual (row, col) of the rune cursor so multi-line prompts never vanish off-screen.
func wrapComposerText(text string, cursor, width int) ([]string, int, int) {
	if width < 4 {
		width = 4
	}
	runes := []rune(text)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}
	lines := []string{""}
	var cur []rune
	curRow, curCol := 0, 0
	placed := false
	for i, r := range runes {
		if i == cursor {
			curRow = len(lines) - 1
			curCol = len(cur)
			placed = true
		}
		if r == '\n' {
			lines[len(lines)-1] = string(cur)
			lines = append(lines, "")
			cur = cur[:0]
			continue
		}
		if len(cur) >= width {
			lines[len(lines)-1] = string(cur)
			lines = append(lines, "")
			cur = cur[:0]
		}
		cur = append(cur, r)
	}
	lines[len(lines)-1] = string(cur)
	if !placed {
		curRow = len(lines) - 1
		curCol = len(cur)
	}
	return lines, curRow, curCol
}
