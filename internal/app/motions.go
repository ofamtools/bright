package app

import (
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/extpage"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/motion"
)

const maxCount = 999999

func (a *App) resetPrefixes() {
	a.ui.setVimCount(0)
	a.ui.setWinPrefix(false)
	a.keymap.Reset()
	if a.regs != nil {
		a.regs.clearPending()
	}
	if a.triggers != nil {
		a.triggers.exit()
	}
	a.closeInputPrefixPopup()
}

// Digits belong to an open chord first (g 2, F 0), then to a motion.
func (a *App) resolveKey(k keymap.Key) bool {
	if a.inputMode() != "insert" && a.keymap.Pending() == "" && len(k.Name) == 1 && k.Name[0] >= '0' && k.Name[0] <= '9' {
		d := int(k.Name[0] - '0')
		if d > 0 || a.ui.currentVimCount() > 0 {
			a.ui.setVimCount(min(maxCount, a.ui.currentVimCount()*10+d))
			return true
		}
	}
	res := a.keymap.Feed(k.Name, a.currentFacts())
	if res.Pending {
		return true
	}
	if res.Cancelled {
		a.ui.takeVimCount(0)
		a.ui.setStatus("No binding for "+res.Sequence, false)
		return true
	}
	count := a.ui.takeVimCount(0)
	if res.Matched {
		args := res.Binding.Args
		if takesCount(res.Binding.Action) && count > 0 {
			args = map[string]any{}
			for key, v := range res.Binding.Args {
				args[key] = v
			}
			args["count"] = count
			args["hasCount"] = true
		}
		if a.ui.onPage(pageExtension) && strings.HasPrefix(res.Binding.Mode, "minor.tool.") {
			return a.tellShown(page.Update{Value: extpage.ToolActionRequest{Action: res.Binding.Action, Args: args}})
		}
		a.executeBoundAction(res.Binding.Action, args)
	}
	return res.Matched
}

// takesCount says whether a number typed before the key belongs to the action.
func takesCount(actionID string) bool {
	switch actionID {
	case "ui.motion", "ui.tabs.move", "task.move_up", "task.move_down", stepAction, pageCommandAction:
		return true
	}
	return false
}

func (a *App) inputMode() string {
	if a.replyFocused() {
		return "insert"
	}
	if a.ui.hasOverlay() {
		if a.ui.isOverlayInsert() {
			return "insert"
		}
		return "picker"
	}
	if a.ui.isSearchEditing() {
		return "insert"
	}
	return a.ui.currentMajorMode()
}

func (a *App) inputBuffer() *textedit.Buffer {
	if a.replyFocused() {
		return nil
	}
	switch a.ui.currentOverlay() {
	case overlayPalette, overlayActions:
		return a.ui.overlayBuffer()
	case overlayNone:
		switch {
		case a.pageSearching():
			return nil
		case a.ui.isSearchEditing():
			return a.activeSearchBuf()
		}
	}
	return nil
}

func (u *uiState) afterInput(buf *textedit.Buffer) {
	switch {
	case buf == u.overlayBuffer():
		u.resetOverlayIndex()
		u.resetOverlayScroll()
	}
}

func readlineDelta(op string) int {
	if op == "previous" {
		return -1
	}
	return 1
}

func (a *App) applyReadline(op string) {
	if a.replyFocused() {
		a.reply.Edit(op)
		a.syncInputPrefixPopup()
		return
	}
	buf := a.inputBuffer()
	if buf == nil {
		if a.pageSearching() && (op == "previous" || op == "next") {
			a.moveCursorReadline(readlineDelta(op))
			return
		}
		a.pageEdit(op)
		a.syncInputPrefixPopup()
		return
	}
	if op == "previous" || op == "next" {
		delta := readlineDelta(op)
		switch {
		case buf == a.ui.overlayBuffer(), a.ui.isSearchEditing():
			a.moveCursorReadline(delta)
		}
		return
	}
	if op == "newline" {
		return
	}
	if buf.ApplyReadline(op) {
		a.ui.afterInput(buf)
		a.syncInputPrefixPopup()
	}
}

// The same target describes the selected record for motion and for binding guards.
type motionTarget struct {
	index            *int
	get              func() int
	set              func(int)
	size, rows, cols int
	viewTop          int
	viewBottom       int
	hasViewport      bool
}

func overlayVisibleRows(boxH, n, previewLines int) int {
	previewH := 0
	if boxH >= 15 && n > 0 {
		previewH = previewLines
	}
	return max(1, boxH-6-previewH)
}

func motionTargetHasCursor(t motionTarget) bool {
	return t.index != nil || (t.get != nil && t.set != nil)
}

func motionTargetPos(t motionTarget) int {
	if t.get != nil {
		return t.get()
	}
	if t.index != nil {
		return *t.index
	}
	return 0
}

func (a *App) motionTarget(facts domain.Facts) motionTarget {
	if a.sideTabsFocused() {
		return a.sideTabsMotion()
	}
	sw, h := a.screen.Size()
	body := max(4, h-2)
	list := func(idx *int, n, rows int) motionTarget {
		vTop, vBot := a.ui.settleOverlayScroll(*idx, n, rows, a.ui.scrolloff())
		return motionTarget{
			index: idx, size: n, rows: max(1, rows), cols: 1,
			viewTop: vTop, viewBottom: vBot, hasViewport: true,
		}
	}
	box := a.ui.modalBox(render.Rect{X: 0, Y: 1, W: sw, H: body})
	boxH := box.H
	if f, ok := a.dialogFacts(); ok {
		return cursorTarget(f.Cursor, boxH, func(i int) { a.tellOpenModal(page.Select{Index: i}) })
	}
	switch a.ui.currentOverlay() {
	case overlayPalette, overlayActions:
		if a.actionsShowScopes(a.ui.currentOverlay()) {
			return a.actionsMotionTarget(facts, boxH)
		}
		n := len(a.overlayActionsList(facts))
		return list(a.ui.overlayCursor(), n, overlayVisibleRows(boxH, n, 4))
	case overlayHelp:
		if a.ui.settingBool(domain.HelpGroupByModeSetting, true) {
			return a.helpMotionTarget(facts, boxH)
		}
		n := len(a.helpBindings(facts))
		return list(a.ui.overlayCursor(), n, overlayVisibleRows(boxH, n, 3))
	case overlayTasks, overlayChecklist:
		return a.modalMotion(a.ui.currentOverlay(), tasks.ModalBox(render.Rect{X: 0, Y: 1, W: sw, H: body}, newPageSnapshot(a)).H)
	}
	return a.hostedMotion(body)
}

func (a *App) moveCursor(delta int) {
	t := a.motionTarget(a.baseFacts())
	if motionTargetHasCursor(t) {
		a.selectIndex(t, motionTargetPos(t)+delta)
	}
}

func (a *App) moveCursorReadline(delta int) {
	t := a.motionTarget(a.baseFacts())
	if !motionTargetHasCursor(t) || t.size <= 0 {
		return
	}
	pos := clampIdx(motionTargetPos(t), t.size)
	if a.ui.settingBool("ui.readline_wrap", true) {
		a.selectIndex(t, cycle(pos, delta, t.size))
		return
	}
	a.selectIndex(t, pos+delta)
}

func (a *App) jumpRoot(step int) {
	if a.ui.hasOverlay() {
		a.tellOpenModal(page.JumpRoot{Delta: step})
		return
	}
	a.tellShown(page.JumpRoot{Delta: step})
}

func (a *App) selectIndex(t motionTarget, idx int) {
	clamped := clampIdx(idx, t.size)
	if t.set != nil {
		t.set(clamped)
	} else {
		*t.index = clamped
	}
}

func cycle(index, step, n int) int { return ((index+step)%n + n) % n }

func (u *uiState) motionCrossBorders() bool {
	return u.settingBool(domain.MotionCrossBordersSetting, true)
}

// crossesBorders is whether a motion of the page goes on in the next region at an edge.
func (a *App) crossesBorders() bool {
	return !a.ui.hasOverlay() && !a.sideTabsFocused() && a.ui.motionCrossBorders()
}

// tellMoves tells the shown page and says whether the focus went somewhere else for it.
func (a *App) tellMoves(in page.Intent) bool {
	before, ok := a.hostedFacts()
	a.tellShown(in)
	if !ok || a.sideTabsFocused() {
		return a.sideTabsFocused()
	}
	after, _ := a.hostedFacts()
	return after.MovedFrom(before)
}

func (a *App) crossColumn(step int) {
	if step < 0 {
		a.windowLeft()
	} else if step > 0 {
		a.tellShown(page.Window{Step: 1})
	}
}

func (a *App) moveColumn(step int) {
	if a.over.dialogOpen() {
		a.tellOpenModal(page.Column{Step: step})
		return
	}
	if ov := a.ui.currentOverlay(); ov == overlayTasks || ov == overlayChecklist {
		a.tellModal(ov, page.Column{Step: step})
		return
	}
	if a.ui.hasOverlay() {
		return
	}
	if !a.crossesBorders() {
		a.tellShown(page.Column{Step: step})
		return
	}
	_, hosted := a.hostedFacts()
	dot := a.dots.FocusIndex()
	if a.tellMoves(page.Column{Step: step}) || !hosted || a.ui.hasOverlay() || a.dots.FocusIndex() != dot {
		return
	}
	a.crossColumn(step)
}

func (a *App) moveLineEdge(start, firstNonBlank bool) {
	if a.sideTabsFocused() {
		return
	}
	key := "$"
	if start {
		key = "0"
		if firstNonBlank {
			key = "^"
		}
	}
	ov := a.ui.currentOverlay()
	if a.over.dialogOpen() {
		if p, ok := a.hosted.modal(ov); ok {
			guards := a.ui.keyGuards()
			maps.Copy(guards, p.Facts(newPageSnapshot(a)).Extra)
			if k, ok := a.hosted.modalKey(ov, key, a.ui.dialogMode(), guards); ok {
				if k.EndsCount {
					a.ui.takeVimCount(0)
				}
				a.tellOpenModal(k.Intent)
			}
		}
		return
	}
	if ov != overlayNone {
		a.hostedModalKey(ov, key, a.ui.dialogMode())
		return
	}
	a.pageKey(key, "normal")
}

func (a *App) applyMotion(args domain.Record) {
	count := max(1, min(args.IntProp("count"), maxCount))
	step := args.IntProp("delta") * count
	unit := args.StringProp("unit")
	f, _ := a.dialogFacts()
	if f.CaretMotions {
		if key := motion.CaretKey(unit, step, args.BoolProp("firstNonBlank")); key != "" {
			a.tellOpenModal(page.Caret{Key: key, Count: max(step, -step)})
			return
		}
	}
	if a.sideTabsFocused() {
		if a.ui.sideTabsOn() && unit == "column" {
			row := a.sideTabs.Row()
			if a.unifiedSideNavActive() && row == pagesAccordionTarget {
				if open := a.pagesAccordionOpen(); step > 0 && !open || step < 0 && open { // l only opens it, h only closes it
					a.togglePagesAccordion()
				}
				return
			}
			if step > 0 && strings.HasPrefix(row, sideNavItemPrefix) {
				a.openSideTab(row)
				return
			}
			if step > 0 && (a.ui.motionCrossBorders() || a.nestedPaneNavActive()) {
				a.openSideTab(row)
			}
			return
		}
		if unit == "root" || unit == "group" {
			if a.ui.sideTabsOn() {
				a.jumpSideGroup(step)
			}
			return
		}
		if !a.ui.sideTabsOn() && (unit == "row" || unit == "item") {
			return
		}
	}
	if unit == "group" {
		return
	}
	if unit == "root" {
		a.jumpRoot(step)
		return
	}
	// Detached pane scrollback on Agents page (pgup/pgdn, ctrl+u/ctrl+d, ctrl+b/ctrl+f;
	// up == back into history, down == forward toward live bottom).
	if !a.ui.hasOverlay() && a.ui.onPage(pageAgents) && !a.ui.inTerminal() && !a.sideTabs.HasKeys() && a.agentTerminalsFocused() {
		if paneID, paneRows, ok := a.focusedDetachedAgentPane(); ok {
			switch unit {
			case "half":
				a.scrollPaneBy(paneID, -step*max(1, paneRows/2))
				return
			case "screen":
				a.scrollPaneBy(paneID, -step*max(1, paneRows-1))
				return
			case "last":
				if a.terms.jumpBottom(paneID) {
					return
				}
			case "first":
				if a.terms.jumpTop(paneID) {
					return
				}
			}
		}
	}
	t := a.motionTarget(a.baseFacts())
	if !motionTargetHasCursor(t) {
		switch {
		case unit == "column" && !a.ui.hasOverlay() && !a.sideTabsFocused():
			a.moveColumn(step)
		case (unit == "item" || unit == "row") && a.crossesBorders():
			a.tellShown(page.Window{Step: step, Vertical: true})
		}
		return
	}
	g := motion.NewGrid(motionTargetPos(t), t.size, t.rows, t.cols)
	if t.hasViewport {
		g = g.WithView(t.viewTop, t.viewBottom)
	}
	switch {
	case unit == "item" || unit == "row":
		wrap := args.BoolProp("wrap")
		switch {
		case wrap && t.size > 0 && a.ui.settingBool("ui.readline_wrap", true):
			a.selectIndex(t, cycle(g.At(), step, t.size))
			return
		case !wrap && a.crossesBorders() && g.AtRowEdge(step) && a.tellMoves(page.Window{Step: step, Vertical: true}):
			return
		case a.ui.paneLayout() == "grid":
			a.selectIndex(t, g.Down(step))
			return
		}
	case unit == "column" && t.cols == 1:
		a.moveColumn(step)
		return
	case unit == "column" && a.crossesBorders() && g.AtColumnEdge(step):
		a.crossColumn(step)
		return
	case (unit == "start" || unit == "end") && t.cols <= 1:
		a.moveLineEdge(unit == "start", args.BoolProp("firstNonBlank"))
		return
	case (unit == "first" || unit == "last") && args.BoolProp("hasCount"):
		a.selectIndex(t, count-1)
		return
	}
	a.selectIndex(t, g.To(unit, step))
}
