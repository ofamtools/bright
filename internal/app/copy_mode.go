package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"unicode"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

type copySelMode int

const (
	copySelNone copySelMode = iota
	copySelChar
	copySelLine
)

// copyModeState holds strictly encapsulated tmux/Vim copy-mode state for a frozen terminal buffer.
type copyModeState struct {
	paneID        string
	title         string
	lines         []string
	styled        [][]vt.Cell
	row           int
	col           int
	scroll        int
	viewRows      int
	selMode       copySelMode
	anchorRow     int
	anchorCol     int
	searchEditing bool
	searchBack    bool
	searchQuery   string
	searchBuf     *textedit.Buffer
	returnToLive  bool
	returnToCard  bool
	inline        bool
	lastRect      render.Rect
	gPending      bool
	vimCount      int
}

func newCopyModeState(paneID, title string, lines []string, styled [][]vt.Cell, row, col, scroll, viewRows int, returnToLive, returnToCard bool) *copyModeState {
	return &copyModeState{
		paneID:       paneID,
		title:        title,
		lines:        lines,
		styled:       styled,
		row:          row,
		col:          col,
		scroll:       scroll,
		viewRows:     viewRows,
		searchBuf:    textedit.New(""),
		returnToLive: returnToLive,
		returnToCard: returnToCard,
	}
}

func (a *App) resolveCopyModePaneID(explicitID string) string {
	if id := strings.TrimSpace(explicitID); id != "" {
		return id
	}
	if a.ui.majorMode == "terminal" && a.ui.activeTermPaneID != "" {
		return a.ui.activeTermPaneID
	}
	if a.ui.overlay == overlayCard {
		if pid := a.cardModalTargetPane(); pid != "" {
			return pid
		}
	}
	if a.ui.page == pageAgents {
		if pid, _, ok := a.focusedDetachedAgentPane(); ok {
			return pid
		}
	}
	if rec, ok := a.focusedRecord(); ok {
		if rec.Kind == "pane" {
			return rec.ID
		}
		if pid := rec.StringProp("paneId"); pid != "" {
			return pid
		}
	}
	if a.mux != nil {
		if live := a.mux.List(); len(live) > 0 {
			return live[0].ID
		}
	}
	return ""
}

func (a *App) loadPaneCopyHistory(paneID string) (lines []string, styled [][]vt.Cell, curX, curY, scrollback int, ok bool) {
	if hist, found := mux.SnapshotCopyHistory(a.mux, paneID); found {
		return hist.Lines, hist.Styled, hist.CurX, hist.CurY, hist.Scrollback, true
	}
	if a.store != nil && paneID != "" {
		if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			if out := rec.StringProp("lastOutput"); out != "" {
				ls := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
				return ls, nil, 0, len(ls) - 1, 0, true
			}
		}
	}
	return nil, nil, 0, 0, 0, false
}

func (a *App) openCopyMode(paneID string, returnToLive, returnToCard bool) {
	pid := a.resolveCopyModePaneID(paneID)
	if pid == "" {
		a.setStatus("No terminal pane focused for copy mode", true)
		return
	}
	lines, styled, curX, curY, scrollback, ok := a.loadPaneCopyHistory(pid)
	if !ok || len(lines) == 0 {
		lines = []string{""}
		styled = nil
		curX, curY, scrollback = 0, 0, 0
	}

	// Trim blank trailing lines below the cursor so G lands on real terminal output.
	lastContent := curY
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			if i > lastContent {
				lastContent = i
			}
			break
		}
	}
	if lastContent < len(lines)-1 {
		trimTo := max(0, lastContent)
		lines = lines[:trimTo+1]
		if len(styled) > trimTo+1 {
			styled = styled[:trimTo+1]
		}
	}

	_, sh := a.screen.Size()
	viewRows := max(4, sh-6)
	if r, has := a.terms.lastRect(pid); has && r.H >= 3 {
		viewRows = max(2, r.H-1)
	}

	// If the user already scrolled back while detached, start copy mode at that exact scroll view.
	startRow := clampIdx(curY, len(lines))
	scroll := max(0, startRow-viewRows+1)
	if off := a.terms.scroll(pid); off > 0 {
		if scrollback > 0 {
			topRow := max(0, scrollback-off)
			maxScroll := max(0, len(lines)-viewRows)
			scroll = clampIdx(topRow, maxScroll+1)
			startRow = clampIdx(scroll+min(viewRows-1, max(0, len(lines)-1-scroll)), len(lines))
		} else {
			startRow = clampIdx(len(lines)-1-off, len(lines))
			scroll = max(0, startRow-viewRows+1)
		}
	}
	startCol := clampColOnLine(lines[startRow], curX)

	a.ui.leaderPending = false
	a.ui.majorMode = "normal"
	a.ui.overlay = overlayCopyMode
	a.copyMode = newCopyModeState(
		pid,
		cmp.Or(a.paneTitleByID(pid), pid),
		lines,
		styled,
		startRow,
		startCol,
		scroll,
		viewRows,
		returnToLive,
		returnToCard,
	)
	a.setStatus("COPY MODE · hjkl move · v/V select · /? search · y/enter yank · q/esc exit", false)
}

func (a *App) closeCopyMode() {
	cm := a.copyMode
	a.copyMode = nil
	if cm == nil {
		a.ui.overlay = overlayNone
		return
	}
	pid, returnLive, returnCard := cm.exitTargets()
	if returnCard {
		a.ui.overlay = overlayCard
	} else {
		a.ui.overlay = overlayNone
	}
	if returnLive && a.mux != nil {
		if p, ok := a.mux.Get(pid); ok && p.Alive {
			a.ui.activeTermPaneID = pid
			a.ui.majorMode = "terminal"
		}
	}
}

func (a *App) handleCopyModeKey(k keymap.Key) {
	cm := a.copyMode
	if cm == nil {
		a.ui.overlay = overlayNone
		return
	}
	shouldClose, yanked, hasYank, errMsg := cm.handleKey(k)
	if errMsg != "" {
		a.setStatus(errMsg, true)
	}
	if hasYank {
		a.yankCopyModeText(yanked)
	}
	if shouldClose {
		a.closeCopyMode()
	}
}

func (a *App) yankCopyModeText(txt string) {
	a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{
		Kind:  domain.RegisterText,
		Text:  txt,
		Label: "Terminal copy",
	})
	dispatch.CopyClipboard(txt)
	lineCount := strings.Count(txt, "\n") + 1
	if txt == "" {
		lineCount = 0
	}
	a.setStatus(fmt.Sprintf("Copied %d chars (%d line(s)) from terminal to clipboard & register \"\"", len([]rune(txt)), lineCount), false)
}

func (a *App) copyCardModalBox(r render.Rect) render.Rect {
	if f, ok := a.modalFacts(overlayCard); ok && f.Extra["zoomed"] == "true" {
		return a.zoomedCardBox(r)
	}
	return a.cardModalBox(r)
}

func (a *App) drawCopyMode(r render.Rect, pal render.Palette) {
	cm := a.copyMode
	if cm == nil {
		return
	}
	sw, sh := a.screen.Size()
	screenRect := render.Rect{X: 0, Y: 0, W: sw, H: sh}
	inlineEnabled := a.settingBool("ui.copy_mode_inline", true)
	paneID, _, returnCard := cm.exitTargets()

	var overlayBox render.Rect
	inlineReady := false
	if inlineEnabled {
		if returnCard {
			if p, ok := a.hosted.modal(overlayCard); ok {
				box := a.copyCardModalBox(r)
				p.Draw(page.Canvas{
					Screen:   a.screen,
					Area:     box,
					Palette:  pal,
					Live:     false,
					Terminal: func(t page.Terminal) { a.drawModalTerminal(t, pal) },
					Inset:    a.replyInset(replyInCard, pal),
				}, newPageSnapshot(a))
				overlayBox = box
			}
		}
		if _, ok := a.terms.bestViewportRect(paneID, screenRect); ok {
			a.terms.setInlineCopyPane(paneID)
			inlineReady = true
		}
	}
	if !inlineReady {
		padX := 1
		if r.W < 40 {
			padX = 0
		}
		overlayBox = render.Rect{
			X: r.X + padX,
			Y: r.Y,
			W: max(20, r.W-padX*2),
			H: max(6, r.H),
		}
		cm.renderModal(a.screen, overlayBox, pal)
	}
	a.ui.overlayRect = overlayBox
}

// --- Strictly encapsulated copyModeState methods ---

func (cm *copyModeState) exitTargets() (paneID string, returnLive, returnCard bool) {
	return cm.paneID, cm.returnToLive, cm.returnToCard
}

func (cm *copyModeState) cursorRow() int { return cm.row }

func (cm *copyModeState) isReturnToLive() bool { return cm.returnToLive }

func (cm *copyModeState) isInline() bool { return cm.inline }

func (cm *copyModeState) renderedRect() render.Rect { return cm.lastRect }

func (cm *copyModeState) handleKey(k keymap.Key) (shouldClose bool, yanked string, hasYank bool, errMsg string) {
	// 1. Inline search prompt (/ or ?)
	if cm.searchEditing {
		switch k.Name {
		case "esc":
			cm.searchEditing = false
			return false, "", false, ""
		case "enter":
			cm.searchQuery = cm.searchBuf.String()
			cm.searchEditing = false
			if cm.searchQuery != "" && !cm.findNext(false) {
				return false, "", false, "Pattern not found: " + cm.searchQuery
			}
			return false, "", false, ""
		default:
			cm.searchBuf.HandleReadline(k)
			return false, "", false, ""
		}
	}

	// 2. Pending `g` prefix (`gg` -> top of buffer)
	if cm.gPending {
		cm.gPending = false
		if k.Name == "g" {
			target := 0
			if cm.vimCount > 0 {
				target = cm.vimCount - 1
			}
			cm.vimCount = 0
			cm.moveTo(target, cm.col)
			return false, "", false, ""
		}
	}

	// 3. Numeric Vim counts (1-9, or 0 after non-zero)
	if k.Rune >= '1' && k.Rune <= '9' && len(k.Name) == 1 {
		cm.vimCount = min(9999, cm.vimCount*10+int(k.Rune-'0'))
		return false, "", false, ""
	}
	if k.Rune == '0' && cm.vimCount > 0 && len(k.Name) == 1 {
		cm.vimCount = min(9999, cm.vimCount*10)
		return false, "", false, ""
	}
	cnt := cm.vimCount
	if cnt <= 0 {
		cnt = 1
	}
	hadCount := cm.vimCount > 0
	cm.vimCount = 0

	pageH := max(4, cm.viewRows)
	halfH := max(1, pageH/2)

	switch k.Name {
	case "esc":
		if cm.selMode != copySelNone {
			cm.selMode = copySelNone
			return false, "", false, ""
		}
		return true, "", false, ""
	case "q", "ctrl+c":
		return true, "", false, ""

	case "j", "down":
		cm.moveTo(cm.row+cnt, cm.col)
	case "k", "up":
		cm.moveTo(cm.row-cnt, cm.col)
	case "h", "left":
		cm.moveTo(cm.row, cm.col-cnt)
	case "l", "right":
		cm.moveTo(cm.row, cm.col+cnt)

	case "0":
		cm.col = 0
	case "^":
		cm.col = firstNonBlankCol(cm.currentLine())
	case "$":
		cm.col = maxLineCol(cm.currentLine())
	case "w":
		for i := 0; i < cnt; i++ {
			cm.moveWordForward()
		}
	case "b":
		for i := 0; i < cnt; i++ {
			cm.moveWordBackward()
		}
	case "e":
		for i := 0; i < cnt; i++ {
			cm.moveWordEnd()
		}

	case "g":
		cm.gPending = true
		if hadCount {
			cm.vimCount = cnt
		}
	case "G":
		if hadCount {
			cm.moveTo(cnt-1, cm.col)
		} else {
			cm.moveTo(len(cm.lines)-1, cm.col)
		}
	case "H":
		cm.moveTo(cm.scroll, cm.col)
	case "M":
		cm.moveTo(cm.scroll+min(pageH, len(cm.lines)-cm.scroll)/2, cm.col)
	case "L":
		cm.moveTo(cm.scroll+pageH-1, cm.col)

	case "pgup", "ctrl+u":
		cm.scrollBy(-halfH * cnt)
	case "pgdn", "ctrl+d":
		cm.scrollBy(halfH * cnt)
	case "ctrl+b":
		cm.scrollBy(-(pageH - 1) * cnt)
	case "ctrl+f":
		cm.scrollBy((pageH - 1) * cnt)

	case "v", "space":
		if cm.selMode == copySelChar {
			cm.selMode = copySelNone
		} else {
			if cm.selMode == copySelNone {
				cm.anchorRow, cm.anchorCol = cm.row, cm.col
			}
			cm.selMode = copySelChar
		}
	case "V":
		if cm.selMode == copySelLine {
			cm.selMode = copySelNone
		} else {
			if cm.selMode == copySelNone {
				cm.anchorRow, cm.anchorCol = cm.row, cm.col
			}
			cm.selMode = copySelLine
		}
	case "o":
		if cm.selMode != copySelNone {
			cm.row, cm.anchorRow = cm.anchorRow, cm.row
			cm.col, cm.anchorCol = cm.anchorCol, cm.col
			cm.ensureVisible()
		}

	case "/":
		cm.searchEditing = true
		cm.searchBack = false
		cm.searchBuf.Set(cm.searchQuery)
	case "?":
		cm.searchEditing = true
		cm.searchBack = true
		cm.searchBuf.Set(cm.searchQuery)
	case "n":
		if cm.searchQuery != "" && !cm.findNext(false) {
			return false, "", false, "Pattern not found: " + cm.searchQuery
		}
	case "N":
		if cm.searchQuery != "" && !cm.findNext(true) {
			return false, "", false, "Pattern not found: " + cm.searchQuery
		}

	case "y", "enter":
		return true, cm.selectedText(), true, ""
	case "Y":
		return true, cm.currentLine(), true, ""
	}
	return false, "", false, ""
}

func (cm *copyModeState) findNext(reverse bool) bool {
	q := strings.ToLower(cm.searchQuery)
	if q == "" || len(cm.lines) == 0 {
		return false
	}
	back := cm.searchBack
	if reverse {
		back = !back
	}
	n := len(cm.lines)
	if !back {
		for step := 0; step <= n; step++ {
			r := (cm.row + step) % n
			low := strings.ToLower(cm.lines[r])
			startByte := 0
			if step == 0 {
				startByte = runeColToByte(low, cm.col+1)
			}
			if startByte < len(low) {
				if idx := strings.Index(low[startByte:], q); idx >= 0 {
					col := len([]rune(low[:startByte+idx]))
					cm.moveTo(r, col)
					return true
				}
			}
		}
		return false
	}
	for step := 0; step <= n; step++ {
		r := (cm.row - step + n) % n
		low := strings.ToLower(cm.lines[r])
		endByte := len(low)
		if step == 0 {
			endByte = runeColToByte(low, cm.col)
		}
		if endByte > 0 {
			if idx := strings.LastIndex(low[:endByte], q); idx >= 0 {
				col := len([]rune(low[:idx]))
				cm.moveTo(r, col)
				return true
			}
		}
	}
	return false
}

func (cm *copyModeState) renderSearchPrompt(screen *render.Screen, fx, y, maxX int, pal render.Palette) {
	prefix := "/"
	if cm.searchBack {
		prefix = "?"
	}
	screen.DrawText(fx, y, 1, prefix, pal.Amber, pal.Surface, vt.AttrBold)
	rem := max(4, maxX-fx-2)
	vis, cur := windowLine(cm.searchBuf.String(), cm.searchBuf.Cursor(), rem)
	screen.DrawText(fx+1, y, rem, vis, pal.Text, pal.Surface, vt.AttrBold)
	screen.SetCursor(fx+1+min(cur, max(0, rem-1)), y, true)
}

func (cm *copyModeState) drawModeBadges(screen *render.Screen, fx, y, maxX int, copyLabel, lineLabel string, pal render.Palette) int {
	fx = screen.DrawBadge(fx, y, maxX, copyLabel, pal.Bg, pal.Amber, true) + 1
	if cm.selMode == copySelChar {
		fx = screen.DrawBadge(fx, y, maxX, "VISUAL", pal.Bg, pal.Accent, true) + 1
	} else if cm.selMode == copySelLine {
		fx = screen.DrawBadge(fx, y, maxX, lineLabel, pal.Bg, pal.Accent, true) + 1
	}
	return fx
}

// renderInline draws copy mode directly inside the pane's exact viewport rect with
// full VT colors and a crisp 1-line copy-mode status/search footer at the bottom.
func (cm *copyModeState) renderInline(screen *render.Screen, rect render.Rect, pal render.Palette) {
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	cm.inline = true
	cm.lastRect = rect
	x, iw, bodyY, footerY := rect.X, rect.W, rect.Y, rect.Y+rect.H-1
	viewH := max(1, rect.H-1)
	if rect.H == 1 {
		viewH = 1
	}
	cm.viewRows = viewH
	cm.ensureVisible()

	curX, curY, hasCur := cm.renderRows(screen, x, bodyY, iw, viewH, pal)
	if rect.H < 2 {
		if hasCur {
			screen.SetCursor(curX, curY, true)
		}
		return
	}

	screen.FillRect(render.Rect{X: x, Y: footerY, W: iw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	maxX, fx := x+iw, x
	if cm.searchEditing {
		if iw >= 32 {
			fx = screen.DrawBadge(fx, footerY, maxX, "COPY", pal.Bg, pal.Amber, true) + 1
		}
		cm.renderSearchPrompt(screen, fx, footerY, maxX, pal)
		return
	}
	fx = cm.drawModeBadges(screen, fx, footerY, maxX, "COPY", "V-LINE", pal)
	if cm.searchQuery != "" && fx < maxX-14 {
		fx = screen.DrawBadge(fx, footerY, maxX-12, "/"+truncateTitle(cm.searchQuery, 14), pal.Bg, pal.Cyan, false) + 1
	}
	posBadge := fmt.Sprintf("[%d/%d]", cm.row+1, max(1, len(cm.lines)))
	posX := maxX - len(posBadge) - 1
	if posX > fx+4 {
		screen.DrawTruncated(fx, footerY, posX-fx-1, "hjkl · v/V · /? · y · q", pal.Muted, pal.Surface, 0)
	}
	if posX >= fx {
		screen.DrawText(posX, footerY, len(posBadge), posBadge, pal.Amber, pal.Surface, vt.AttrBold)
	}
	if hasCur {
		screen.SetCursor(curX, curY, true)
	}
}

// renderModal draws the fallback modal overlay when no inline viewport is visible
// or when ui.copy_mode_inline is disabled, still preserving full VT cell colors.
func (cm *copyModeState) renderModal(screen *render.Screen, box render.Rect, pal render.Palette) {
	cm.inline = false
	cm.lastRect = box

	screen.FillRect(box, ' ', pal.Text, pal.Bg, 0)
	screen.DrawBox(box, pal.Amber, pal.Bg, true)

	x, iw := box.X+1, max(4, box.W-2)
	headerY, footerY := box.Y+1, box.Y+box.H-2
	bodyY := headerY + 1
	viewH := max(1, footerY-bodyY)
	cm.viewRows = viewH
	cm.ensureVisible()

	screen.FillRect(render.Rect{X: x, Y: headerY, W: iw, H: 1}, ' ', pal.Text, pal.Surface, 0)
	hx, maxX := x+1, x+iw
	hx = cm.drawModeBadges(screen, hx, headerY, maxX, "COPY MODE", "VISUAL LINE", pal)
	hx = screen.DrawTruncated(hx, headerY, max(8, maxX-hx-24), cm.title, pal.Text, pal.Surface, vt.AttrBold) + 1
	if cm.searchQuery != "" && hx < maxX-18 {
		hx = screen.DrawBadge(hx, headerY, maxX-14, "/"+truncateTitle(cm.searchQuery, 16), pal.Bg, pal.Cyan, false) + 1
	}
	posBadge := fmt.Sprintf("[%d/%d]", cm.row+1, len(cm.lines))
	if len(posBadge) < maxX-hx {
		screen.DrawText(maxX-len(posBadge)-1, headerY, len(posBadge), posBadge, pal.Amber, pal.Surface, vt.AttrBold)
	}

	curX, curY, hasCur := cm.renderRows(screen, x, bodyY, iw, viewH, pal)

	screen.FillRect(render.Rect{X: x, Y: footerY, W: iw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	if cm.searchEditing {
		cm.renderSearchPrompt(screen, x+1, footerY, maxX, pal)
		return
	}
	screen.DrawTruncated(x+1, footerY, iw-2, "hjkl/w/b/0/$/gg/G move · ctrl+u/d/b/f scroll · v/V select · /? search n/N · y/enter copy · q/esc exit", pal.Muted, pal.Surface, 0)
	if hasCur {
		screen.SetCursor(curX, curY, true)
	}
}

func (cm *copyModeState) renderRows(screen *render.Screen, x, bodyY, iw, viewH int, pal render.Palette) (curScreenX, curScreenY int, hasCursor bool) {
	sr1, sc1, sr2, sc2 := cm.selectionBounds()
	qLower := strings.ToLower(cm.searchQuery)
	for vy := 0; vy < viewH; vy++ {
		lineIdx := cm.scroll + vy
		y := bodyY + vy
		if lineIdx >= len(cm.lines) {
			screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
			screen.DrawText(x, y, 1, "~", pal.Muted, pal.Bg, 0)
			continue
		}
		var matchMask []bool
		if qLower != "" {
			matchMask = searchMatchMask(cm.lines[lineIdx], qLower)
		}
		var cells []vt.Cell
		if lineIdx < len(cm.styled) && len(cm.styled[lineIdx]) > 0 {
			cells = cm.styled[lineIdx]
		}
		if cx, ok := cm.renderRow(screen, x, y, iw, lineIdx, cm.lines[lineIdx], cells, matchMask, sr1, sc1, sr2, sc2, pal); ok {
			curScreenX, curScreenY, hasCursor = cx, y, true
		}
	}
	return curScreenX, curScreenY, hasCursor
}

func (cm *copyModeState) styleCell(lineIdx, runeIdx int, base vt.Cell, matchMask []bool, sr1, sc1, sr2, sc2 int, pal render.Palette) (vt.Cell, bool) {
	ch := base.Rune
	if ch == 0 {
		ch = ' '
	}
	fg, bg, attrs := base.FG, base.BG, base.Attrs
	if fg.IsDefault() {
		fg = pal.Text
	}
	if bg.IsDefault() {
		bg = pal.Bg
	}
	if runeIdx < len(matchMask) && matchMask[runeIdx] {
		fg, bg = pal.Bg, pal.Amber
		attrs &^= vt.AttrReverse
	}
	if cm.selMode != copySelNone && isCellSelected(lineIdx, runeIdx, cm.selMode, sr1, sc1, sr2, sc2) {
		if base.FG.IsDefault() || base.FG == pal.FocusBg {
			fg = pal.Text
		}
		bg = pal.FocusBg
		attrs = (attrs &^ vt.AttrReverse) | vt.AttrBold
	}
	isCur := lineIdx == cm.row && runeIdx == cm.col
	if isCur {
		fg, bg = pal.Bg, pal.Focus
		attrs = (attrs &^ vt.AttrReverse) | vt.AttrBold
	}
	w := base.Width
	if w == 0 {
		w = 1
	}
	return vt.Cell{Rune: ch, FG: fg, BG: bg, Attrs: attrs, Width: w}, isCur
}

func (cm *copyModeState) renderRow(screen *render.Screen, x, y, iw, lineIdx int, line string, cells []vt.Cell, matchMask []bool, sr1, sc1, sr2, sc2 int, pal render.Palette) (curX int, hasCur bool) {
	vx, runeIdx := 0, 0
	if len(cells) > 0 {
		for _, c := range cells {
			if vx >= iw {
				break
			}
			if c.Width == 0 {
				continue
			}
			w := max(1, int(c.Width))
			if vx+w > iw {
				screen.SetCell(x+vx, y, vt.Cell{Rune: ' ', FG: pal.Text, BG: pal.Bg, Width: 1})
				vx++
				break
			}
			styled, isCur := cm.styleCell(lineIdx, runeIdx, c, matchMask, sr1, sc1, sr2, sc2, pal)
			if isCur {
				curX, hasCur = x+vx, true
			}
			screen.SetCell(x+vx, y, styled)
			if w == 2 && vx+1 < iw {
				screen.SetCell(x+vx+1, y, vt.Cell{Rune: 0, FG: styled.FG, BG: styled.BG, Attrs: styled.Attrs, Width: 0})
			}
			vx += w
			runeIdx++
		}
	} else {
		for _, r := range []rune(line) {
			if vx >= iw {
				break
			}
			styled, isCur := cm.styleCell(lineIdx, runeIdx, vt.Cell{Rune: r, Width: 1}, matchMask, sr1, sc1, sr2, sc2, pal)
			if isCur {
				curX, hasCur = x+vx, true
			}
			screen.SetCell(x+vx, y, styled)
			vx++
			runeIdx++
		}
	}
	for vx < iw {
		styled, isCur := cm.styleCell(lineIdx, runeIdx, vt.Cell{Rune: ' ', Width: 1}, matchMask, sr1, sc1, sr2, sc2, pal)
		if isCur && !hasCur {
			curX, hasCur = x+vx, true
		}
		screen.SetCell(x+vx, y, styled)
		vx++
		runeIdx++
	}
	if lineIdx == cm.row && !hasCur {
		curX, hasCur = x+iw-1, true
	}
	return curX, hasCur
}

func (cm *copyModeState) currentLine() string {
	if len(cm.lines) == 0 {
		return ""
	}
	return cm.lines[clampIdx(cm.row, len(cm.lines))]
}

func (cm *copyModeState) moveTo(row, col int) {
	if len(cm.lines) == 0 {
		cm.row, cm.col = 0, 0
		return
	}
	cm.row = clampIdx(row, len(cm.lines))
	cm.col = clampColOnLine(cm.lines[cm.row], col)
	cm.ensureVisible()
}

func (cm *copyModeState) scrollBy(delta int) {
	if len(cm.lines) == 0 {
		return
	}
	pageH := max(1, cm.viewRows)
	maxScroll := max(0, len(cm.lines)-pageH)
	cm.scroll = clampIdx(cm.scroll+delta, maxScroll+1)
	cm.row = clampIdx(cm.row+delta, len(cm.lines))
	cm.col = clampColOnLine(cm.lines[cm.row], cm.col)
	cm.ensureVisible()
}

func (cm *copyModeState) ensureVisible() {
	pageH := max(1, cm.viewRows)
	if cm.row < cm.scroll {
		cm.scroll = cm.row
	} else if cm.row >= cm.scroll+pageH {
		cm.scroll = cm.row - pageH + 1
	}
	cm.scroll = max(0, min(cm.scroll, max(0, len(cm.lines)-pageH)))
}

func (cm *copyModeState) selectionBounds() (r1, c1, r2, c2 int) {
	r1, c1 = cm.anchorRow, cm.anchorCol
	r2, c2 = cm.row, cm.col
	if r1 > r2 || (r1 == r2 && c1 > c2) {
		r1, c1, r2, c2 = r2, c2, r1, c1
	}
	return r1, c1, r2, c2
}

func (cm *copyModeState) selectedText() string {
	if len(cm.lines) == 0 {
		return ""
	}
	if cm.selMode == copySelNone {
		return cm.currentLine()
	}
	r1, c1, r2, c2 := cm.selectionBounds()
	r1 = clampIdx(r1, len(cm.lines))
	r2 = clampIdx(r2, len(cm.lines))
	if cm.selMode == copySelLine {
		return strings.Join(cm.lines[r1:r2+1], "\n")
	}
	if r1 == r2 {
		runes := []rune(cm.lines[r1])
		if len(runes) == 0 || c1 >= len(runes) {
			return ""
		}
		end := min(len(runes), c2+1)
		return string(runes[c1:end])
	}
	var out []string
	for r := r1; r <= r2; r++ {
		runes := []rune(cm.lines[r])
		switch r {
		case r1:
			if c1 < len(runes) {
				out = append(out, string(runes[c1:]))
			} else {
				out = append(out, "")
			}
		case r2:
			end := min(len(runes), c2+1)
			out = append(out, string(runes[:end]))
		default:
			out = append(out, cm.lines[r])
		}
	}
	return strings.Join(out, "\n")
}

func (cm *copyModeState) moveWordForward() {
	runes := []rune(cm.currentLine())
	c := cm.col
	n := len(runes)
	if c < n {
		cls := wordClass(runes[c])
		for c < n && wordClass(runes[c]) == cls {
			c++
		}
		for c < n && unicode.IsSpace(runes[c]) {
			c++
		}
	}
	if c < n {
		cm.col = c
		return
	}
	if cm.row+1 < len(cm.lines) {
		cm.moveTo(cm.row+1, firstNonBlankCol(cm.lines[cm.row+1]))
	}
}

func (cm *copyModeState) moveWordBackward() {
	runes := []rune(cm.currentLine())
	c := cm.col
	if c == 0 {
		if cm.row > 0 {
			cm.moveTo(cm.row-1, maxLineCol(cm.lines[cm.row-1]))
		}
		return
	}
	c--
	for c > 0 && unicode.IsSpace(runes[c]) {
		c--
	}
	cls := wordClass(runes[c])
	for c > 0 && wordClass(runes[c-1]) == cls {
		c--
	}
	cm.col = c
}

func (cm *copyModeState) moveWordEnd() {
	runes := []rune(cm.currentLine())
	n := len(runes)
	if n == 0 {
		return
	}
	c := cm.col
	if c+1 < n {
		c++
		for c < n && unicode.IsSpace(runes[c]) {
			c++
		}
		if c < n {
			cls := wordClass(runes[c])
			for c+1 < n && wordClass(runes[c+1]) == cls {
				c++
			}
			cm.col = c
			return
		}
	}
	if cm.row+1 < len(cm.lines) {
		cm.moveTo(cm.row+1, firstNonBlankCol(cm.lines[cm.row+1]))
	}
}

func wordClass(r rune) int {
	if unicode.IsSpace(r) {
		return 0
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
		return 1
	}
	return 2
}

func clampColOnLine(line string, col int) int { return max(0, min(col, maxLineCol(line))) }
func maxLineCol(line string) int              { return max(0, len([]rune(line))-1) }

func firstNonBlankCol(line string) int {
	for i, r := range []rune(line) {
		if !unicode.IsSpace(r) {
			return i
		}
	}
	return 0
}

func isCellSelected(r, c int, mode copySelMode, r1, c1, r2, c2 int) bool {
	if r < r1 || r > r2 {
		return false
	}
	if mode == copySelLine {
		return true
	}
	switch {
	case r == r1 && r == r2:
		return c >= c1 && c <= c2
	case r == r1:
		return c >= c1
	case r == r2:
		return c <= c2
	default:
		return true
	}
}

func runeColToByte(s string, runeCol int) int {
	if runeCol <= 0 {
		return 0
	}
	i := 0
	for byteIdx := range s {
		if i == runeCol {
			return byteIdx
		}
		i++
	}
	return len(s)
}

func searchMatchMask(line, qLower string) []bool {
	runes := []rune(line)
	if len(runes) == 0 || qLower == "" {
		return nil
	}
	low := strings.ToLower(line)
	qLen := len([]rune(qLower))
	var mask []bool
	off := 0
	for off < len(low) {
		idx := strings.Index(low[off:], qLower)
		if idx < 0 {
			break
		}
		if mask == nil {
			mask = make([]bool, len(runes))
		}
		startCol := len([]rune(low[:off+idx]))
		for k := 0; k < qLen && startCol+k < len(mask); k++ {
			mask[startCol+k] = true
		}
		off += idx + len(qLower)
	}
	return mask
}
