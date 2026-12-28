package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/modal"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// copyModeBindingTable reuses modal's Vim motions, visual selections, text objects, view
// commands, and marks while disabling all mutating/insert commands and preserving tmux
// copy-mode conventions (space toggles visual selection, pgup/pgdn scroll half-page, enter yanks).
var copyModeBindingTable = func() []modal.Binding {
	var out []modal.Binding
	for _, b := range modal.DefaultBindings() {
		keep := b.Mode == "motion" || b.Mode == "object" ||
			strings.HasPrefix(b.Command, "visual.") ||
			strings.HasPrefix(b.Command, "view.") ||
			strings.HasPrefix(b.Command, "mark.")
		if !keep {
			out = append(out, modal.Binding{Mode: b.Mode, Keys: b.Keys, Command: ""})
		}
	}
	return append(out,
		modal.Binding{Mode: "motion", Keys: "space", Command: ""},
		modal.Binding{Mode: "motion", Keys: "enter", Command: ""},
		modal.Binding{Mode: "normal", Keys: "space", Command: "visual.chars"},
		modal.Binding{Mode: "visual", Keys: "space", Command: "visual.chars"},
		modal.Binding{Mode: "motion", Keys: "pgup", Command: "move.half_up"},
		modal.Binding{Mode: "motion", Keys: "pgdn", Command: "move.half_down"},
	)
}()

// copyModeState holds strictly encapsulated tmux/Vim copy-mode state backed by modal.Editor.
type copyModeState struct {
	paneID        string
	title         string
	ed            *modal.Editor
	styled        [][]vt.Cell
	links         []vt.Link
	viewRows      int
	searchEditing bool
	searchBack    bool
	searchBuf     *textedit.Buffer
	returnToLive  bool
	returnToCard  bool
	inline        bool
	lastRect      render.Rect
}

func newCopyModeState(paneID, title string, lines []string, styled [][]vt.Cell, row, col, scroll, viewRows int, returnToLive, returnToCard bool) *copyModeState {
	if len(lines) == 0 {
		lines = []string{""}
	}
	ed := modal.New(strings.Join(lines, "\n")+"\n", modal.Options{Bindings: copyModeBindingTable})
	ed.Go(modal.Pos{Line: row, Col: col})
	ed.Settle(max(1, viewRows), 0, nil)
	if delta := scroll - ed.Top(); delta != 0 {
		ed.Scroll(delta)
	}
	return &copyModeState{
		paneID:       paneID,
		title:        title,
		ed:           ed,
		styled:       styled,
		viewRows:     max(1, viewRows),
		searchBuf:    textedit.New(""),
		returnToLive: returnToLive,
		returnToCard: returnToCard,
	}
}

func (a *App) resolveCopyModePaneID(explicitID string) string {
	if id := strings.TrimSpace(explicitID); id != "" {
		return id
	}
	if a.ui.inTerminal() && a.ui.attachedPane() != "" {
		return a.ui.attachedPane()
	}
	if a.ui.showsOverlay(overlayCard) {
		if pid := a.cardModalTargetPane(); pid != "" {
			return pid
		}
	}
	if a.ui.onPage(pageAgents) {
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

func (a *App) loadPaneCopyHistory(paneID string) (lines []string, styled [][]vt.Cell, links []vt.Link, curX, curY, scrollback int, ok bool) {
	if hist, found := mux.SnapshotCopyHistory(a.mux, paneID); found {
		return hist.Lines, hist.Styled, hist.Links, hist.CurX, hist.CurY, hist.Scrollback, true
	}
	if a.store != nil && paneID != "" {
		if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			if out := rec.StringProp("lastOutput"); out != "" {
				ls := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
				return ls, nil, nil, 0, len(ls) - 1, 0, true
			}
		}
	}
	return nil, nil, nil, 0, 0, 0, false
}

func (a *App) openCopyMode(paneID string, returnToLive, returnToCard bool) {
	pid := a.resolveCopyModePaneID(paneID)
	if pid == "" {
		a.ui.setStatus("No terminal pane focused for copy mode", true)
		return
	}
	lines, styled, links, curX, curY, scrollback, ok := a.loadPaneCopyHistory(pid)
	if !ok || len(lines) == 0 {
		lines = []string{""}
		styled, links = nil, nil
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

	a.ui.setLeaderPending(false)
	a.ui.setInsert(false)
	a.ui.setOverlay(overlayCopyMode)
	a.copyMode = newCopyModeState(
		pid,
		cmp.Or(a.paneTitleByID(pid), pid),
		lines,
		styled,
		startRow,
		curX,
		scroll,
		viewRows,
		returnToLive,
		returnToCard,
	)
	a.copyMode.setLinks(links)
	a.ui.setStatus("COPY MODE · hjkl move · v/V select · /? search · y/enter yank · q/esc exit", false)
}

func (a *App) closeCopyMode() {
	cm := a.copyMode
	a.copyMode = nil
	if cm == nil {
		a.ui.setOverlay(overlayNone)
		return
	}
	pid, returnLive, returnCard := cm.exitTargets()
	if returnCard {
		a.ui.setOverlay(overlayCard)
	} else {
		a.ui.setOverlay(overlayNone)
	}
	if returnLive && a.mux != nil {
		if p, ok := a.mux.Get(pid); ok && p.Alive {
			a.ui.attachTerminal(pid)
		}
	}
}

func (a *App) handleCopyModeKey(k keymap.Key) {
	cm := a.copyMode
	if cm == nil {
		a.ui.setOverlay(overlayNone)
		return
	}
	shouldClose, yanked, hasYank, errMsg := cm.handleKey(k)
	if errMsg != "" {
		a.ui.setStatus(errMsg, true)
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
	a.ui.setStatus(fmt.Sprintf("Copied %d chars (%d line(s)) from terminal to clipboard & register \"\"", len([]rune(txt)), lineCount), false)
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
	inlineEnabled := a.ui.settingBool("ui.copy_mode_inline", true)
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
	a.ui.setOverlayRect(overlayBox)
}

// --- Strictly encapsulated copyModeState methods ---

func (cm *copyModeState) setLinks(links []vt.Link) { cm.links = links }

func (cm *copyModeState) exitTargets() (paneID string, returnLive, returnCard bool) {
	return cm.paneID, cm.returnToLive, cm.returnToCard
}

func (cm *copyModeState) cursorRow() int { return cm.ed.Cursor().Line }

func (cm *copyModeState) isReturnToLive() bool { return cm.returnToLive }

func (cm *copyModeState) isInline() bool { return cm.inline }

func (cm *copyModeState) renderedRect() render.Rect { return cm.lastRect }

func (cm *copyModeState) currentLine() string { return cm.ed.Line(cm.ed.Cursor().Line) }

func (cm *copyModeState) selectedText() string {
	from, to, ok := cm.ed.Selection()
	if !ok {
		return cm.currentLine()
	}
	return cm.ed.Text()[cm.ed.Offset(from):cm.ed.Offset(to)]
}

func (cm *copyModeState) handleKey(k keymap.Key) (shouldClose bool, yanked string, hasYank bool, errMsg string) {
	// 1. Inline search prompt (/ or ?)
	if cm.searchEditing {
		switch k.Name {
		case "esc":
			cm.searchEditing = false
			return false, "", false, ""
		case "enter":
			q := cm.searchBuf.String()
			cm.searchEditing = false
			cm.ed.Search(q)
			if q != "" {
				return false, "", false, cm.searchStep(false)
			}
			return false, "", false, ""
		default:
			cm.searchBuf.HandleReadline(k)
			return false, "", false, ""
		}
	}

	// 2. Copy-mode overlay controls when modal.Editor is not awaiting a prefix or char argument
	typed := cm.ed.Typed()
	if typed == "" {
		switch k.Name {
		case "esc":
			if !cm.ed.Selecting() {
				return true, "", false, ""
			}
		case "q", "ctrl+c":
			return true, "", false, ""
		case "/", "?":
			cm.searchEditing = true
			cm.searchBack = k.Name == "?"
			cm.searchBuf.Set(cm.ed.Searching())
			return false, "", false, ""
		case "y", "enter":
			return true, cm.selectedText(), true, ""
		case "Y":
			return true, cm.currentLine(), true, ""
		}
	}

	// 3. Delegate all Vim motions, counts, f/F/t/T, visual selections, and search jumps to modal.Editor
	mk := modal.Key{Name: k.Name, Rune: k.Rune}
	if (typed == "" || isDigits(typed)) && (mk.Name == "n" || mk.Name == "N") {
		if cm.ed.Searching() == "" {
			if typed != "" {
				cm.ed.Press(modal.Key{Name: "esc"})
			}
			return false, "", false, ""
		}
		if cm.searchBack {
			if mk.Name == "n" {
				mk = modal.Key{Name: "N", Rune: 'N'}
			} else {
				mk = modal.Key{Name: "n", Rune: 'n'}
			}
		}
	}
	if typed == "" {
		switch mk.Name {
		case "*":
			cm.searchBack = false
		case "#":
			cm.searchBack = true
		}
	}
	return false, "", false, cm.pressModal(mk)
}

func (cm *copyModeState) pressModal(mk modal.Key) string {
	out := cm.ed.Press(mk)
	cm.ed.Settle(max(1, cm.viewRows), 0, nil)
	for _, ev := range out.Events {
		if ev.Kind == modal.Message && ev.Failed {
			return ev.Text
		}
	}
	return ""
}

func (cm *copyModeState) searchStep(reverse bool) string {
	back := cm.searchBack
	if reverse {
		back = !back
	}
	if back {
		return cm.pressModal(modal.Key{Name: "N", Rune: 'N'})
	}
	return cm.pressModal(modal.Key{Name: "n", Rune: 'n'})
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
	switch cm.ed.Mode() {
	case modal.Visual:
		fx = screen.DrawBadge(fx, y, maxX, "VISUAL", pal.Bg, pal.Accent, true) + 1
	case modal.VisualLines:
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
	cm.ed.Settle(viewH, 0, nil)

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
	if q := cm.ed.Searching(); q != "" && fx < maxX-14 {
		fx = screen.DrawBadge(fx, footerY, maxX-12, "/"+truncateTitle(q, 14), pal.Bg, pal.Cyan, false) + 1
	}
	posBadge := fmt.Sprintf("[%d/%d]", cm.ed.Cursor().Line+1, max(1, cm.ed.Lines()))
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
	cm.ed.Settle(viewH, 0, nil)

	screen.FillRect(render.Rect{X: x, Y: headerY, W: iw, H: 1}, ' ', pal.Text, pal.Surface, 0)
	hx, maxX := x+1, x+iw
	hx = cm.drawModeBadges(screen, hx, headerY, maxX, "COPY MODE", "VISUAL LINE", pal)
	hx = screen.DrawTruncated(hx, headerY, max(8, maxX-hx-24), cm.title, pal.Text, pal.Surface, vt.AttrBold) + 1
	if q := cm.ed.Searching(); q != "" && hx < maxX-18 {
		hx = screen.DrawBadge(hx, headerY, maxX-14, "/"+truncateTitle(q, 16), pal.Bg, pal.Cyan, false) + 1
	}
	posBadge := fmt.Sprintf("[%d/%d]", cm.ed.Cursor().Line+1, max(1, cm.ed.Lines()))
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
	selFrom, selTo, hasSel := cm.ed.Selection()
	lineSel := cm.ed.Mode() == modal.VisualLines
	cur := cm.ed.Cursor()
	top := cm.ed.Top()
	lineCount := cm.ed.Lines()
	for vy := 0; vy < viewH; vy++ {
		lineIdx := top + vy
		y := bodyY + vy
		if lineIdx >= lineCount {
			screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
			screen.DrawText(x, y, 1, "~", pal.Muted, pal.Bg, 0)
			continue
		}
		var cells []vt.Cell
		if lineIdx < len(cm.styled) && len(cm.styled[lineIdx]) > 0 {
			cells = cm.styled[lineIdx]
		}
		if cx, ok := cm.renderRow(screen, x, y, iw, lineIdx, cm.ed.Line(lineIdx), cells, cm.ed.Matches(lineIdx), cur, hasSel, lineSel, selFrom, selTo, pal); ok {
			curScreenX, curScreenY, hasCursor = cx, y, true
		}
	}
	return curScreenX, curScreenY, hasCursor
}

func (cm *copyModeState) styleCell(lineIdx, runeIdx int, base vt.Cell, matches [][2]int, cur modal.Pos, hasSel, lineSel bool, selFrom, selTo modal.Pos, pal render.Palette) (vt.Cell, bool) {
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
	if inMatchRanges(runeIdx, matches) {
		fg, bg = pal.Bg, pal.Amber
		attrs &^= vt.AttrReverse
	}
	if hasSel && posSelected(lineIdx, runeIdx, lineSel, selFrom, selTo) {
		if base.FG.IsDefault() || base.FG == pal.FocusBg {
			fg = pal.Text
		}
		bg = pal.FocusBg
		attrs = (attrs &^ vt.AttrReverse) | vt.AttrBold
	}
	isCur := lineIdx == cur.Line && runeIdx == cur.Col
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

func (cm *copyModeState) renderRow(screen *render.Screen, x, y, iw, lineIdx int, line string, cells []vt.Cell, matches [][2]int, cur modal.Pos, hasSel, lineSel bool, selFrom, selTo modal.Pos, pal render.Palette) (curX int, hasCur bool) {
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
			styled, isCur := cm.styleCell(lineIdx, runeIdx, c, matches, cur, hasSel, lineSel, selFrom, selTo, pal)
			if c.Link != 0 && int(c.Link) <= len(cm.links) {
				styled.Link = screen.InternLink(cm.links[c.Link-1])
			}
			if isCur {
				curX, hasCur = x+vx, true
			}
			screen.SetCell(x+vx, y, styled)
			if w == 2 && vx+1 < iw {
				screen.SetCell(x+vx+1, y, vt.Cell{Rune: 0, FG: styled.FG, BG: styled.BG, Attrs: styled.Attrs, Width: 0, Link: styled.Link})
			}
			vx += w
			runeIdx++
		}
	} else {
		for _, r := range []rune(line) {
			if vx >= iw {
				break
			}
			styled, isCur := cm.styleCell(lineIdx, runeIdx, vt.Cell{Rune: r, Width: 1}, matches, cur, hasSel, lineSel, selFrom, selTo, pal)
			if isCur {
				curX, hasCur = x+vx, true
			}
			screen.SetCell(x+vx, y, styled)
			vx++
			runeIdx++
		}
	}
	for vx < iw {
		styled, isCur := cm.styleCell(lineIdx, runeIdx, vt.Cell{Rune: ' ', Width: 1}, matches, cur, hasSel, lineSel, selFrom, selTo, pal)
		if isCur && !hasCur {
			curX, hasCur = x+vx, true
		}
		screen.SetCell(x+vx, y, styled)
		vx++
		runeIdx++
	}
	if lineIdx == cur.Line && !hasCur {
		curX, hasCur = x+iw-1, true
	}
	return curX, hasCur
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func inMatchRanges(col int, ranges [][2]int) bool {
	for _, r := range ranges {
		if col >= r[0] && col < r[1] {
			return true
		}
	}
	return false
}

func posSelected(line, col int, lineSel bool, from, to modal.Pos) bool {
	if lineSel {
		return line >= from.Line && line <= to.Line
	}
	p := modal.Pos{Line: line, Col: col}
	return !p.Before(from) && p.Before(to)
}
