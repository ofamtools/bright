package app

import (
	"maps"
	"slices"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/tasks"
	"bright/internal/render"
	"bright/internal/textedit"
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
		a.executeBoundAction(res.Binding.Action, args)
	}
	return res.Matched
}

// takesCount says whether a number typed before the key belongs to the action.
func takesCount(actionID string) bool {
	switch actionID {
	case "ui.motion", "ui.tabs.move", "task.move_up", "task.move_down", stepAction:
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
	if a.prototypeLive() {
		return "live"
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
		n := len(a.overlayActionsList(facts))
		return list(a.ui.overlayCursor(), n, overlayVisibleRows(boxH, n, 4))
	case overlayHelp:
		n := len(a.helpBindings(facts))
		return list(a.ui.overlayCursor(), n, overlayVisibleRows(boxH, n, 3))
	case overlayTasks, overlayChecklist:
		return a.modalMotion(a.ui.currentOverlay(), tasks.ModalBox(render.Rect{X: 0, Y: 1, W: sw, H: body}, newPageSnapshot(a)).H)
	}
	if a.ui.onPage(pagePrototypes) {
		return a.prototypeTarget(body)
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

func (a *App) moveColumn(step int) {
	if a.over.dialogOpen() {
		a.tellOpenModal(page.Column{Step: step})
		return
	}
	if a.ui.hasOverlay() {
		return
	}
	switch a.ui.currentPage() {
	case pagePrototypes:
		a.prototypes.stepSkill(step)
	default:
		if a.sideTabsFocused() || !a.ui.motionCrossBorders() {
			a.tellShown(page.Column{Step: step})
			return
		}
		before, ok := a.hostedFacts()
		dot := a.dots.FocusIndex()
		a.tellShown(page.Column{Step: step})
		if !ok || a.ui.hasOverlay() || a.sideTabsFocused() || a.dots.FocusIndex() != dot {
			return
		}
		if after, _ := a.hostedFacts(); !movedInPage(before, after) {
			if step < 0 {
				a.windowLeft()
			} else if step > 0 {
				a.tellShown(page.Window{Step: 1})
			}
		}
	}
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
		var key string
		switch unit {
		case "column":
			key = "right"
			if step < 0 {
				key = "left"
			}
		case "start":
			key = "0"
			if args.BoolProp("firstNonBlank") {
				key = "^"
			}
		case "end":
			key = "$"
		}
		if key != "" {
			a.tellOpenModal(page.Caret{Key: key, Count: max(step, -step)})
			return
		}
	}
	if a.sideTabsFocused() {
		if a.ui.sideTabsOn() && unit == "column" {
			if step > 0 && (a.ui.motionCrossBorders() || a.nestedPaneNavActive()) {
				a.sideTabs.leave()
			}
			return
		}
		// The list goes down, the line at the top goes to the right. They have no other way.
		none := []string{"group", "root"}
		if !a.ui.sideTabsOn() {
			none = []string{"group", "root", "row", "item"}
		}
		if slices.Contains(none, unit) {
			return
		}
	}
	if unit == "group" {
		a.moveGroup(step)
		return
	}
	if unit == "root" {
		a.jumpRoot(step)
		return
	}
	// Detached pane scrollback on Agents page (pgup/pgdn, ctrl+u/ctrl+d, ctrl+b/ctrl+f;
	// up == back into history, down == forward toward live bottom).
	if !a.ui.hasOverlay() && a.ui.onPage(pageAgents) && !a.ui.inTerminal() && !a.sideTabs.hasKeys() && a.agentTerminalsFocused() {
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
		if !a.ui.hasOverlay() && !a.sideTabsFocused() {
			switch unit {
			case "column":
				a.moveColumn(step)
			case "item", "row":
				if a.ui.motionCrossBorders() {
					a.tellShown(page.Window{Step: step, Vertical: true})
				}
			}
		}
		return
	}
	pos := clampIdx(motionTargetPos(t), t.size)
	rowStart := pos - pos%t.cols
	rowEnd := min(t.size-1, rowStart+t.cols-1)
	next := pos
	switch unit {
	case "item", "row":
		if args.BoolProp("wrap") && a.ui.settingBool("ui.readline_wrap", true) && t.size > 0 {
			next = cycle(pos, step, t.size)
		} else {
			if !args.BoolProp("wrap") && !a.ui.hasOverlay() && !a.sideTabsFocused() && a.ui.motionCrossBorders() {
				atTop := step < 0 && (t.size == 0 || (t.cols <= 1 && pos == 0) || (t.cols > 1 && pos/t.cols == 0))
				atBottom := step > 0 && (t.size == 0 || (t.cols <= 1 && pos >= t.size-1) || (t.cols > 1 && pos/t.cols >= (t.size-1)/t.cols))
				if atTop || atBottom {
					before, ok := a.hostedFacts()
					a.tellShown(page.Window{Step: step, Vertical: true})
					if a.sideTabsFocused() {
						return
					}
					if ok {
						if after, _ := a.hostedFacts(); movedInPage(before, after) {
							return
						}
					}
				}
			}
			next = pos + step
			if t.cols > 1 && a.ui.paneLayout() == "grid" {
				row := clampIdx(pos/t.cols+step, (t.size+t.cols-1)/t.cols)
				next = row*t.cols + pos%t.cols
			}
		}
	case "column":
		if t.cols == 1 {
			a.moveColumn(step)
			return
		}
		if !a.ui.hasOverlay() && !a.sideTabsFocused() && a.ui.motionCrossBorders() {
			if step < 0 && (t.size == 0 || pos == rowStart) {
				a.windowLeft()
				return
			}
			if step > 0 && (t.size == 0 || pos == rowEnd) {
				a.tellShown(page.Window{Step: 1})
				return
			}
		}
		next = max(rowStart, min(rowEnd, pos+step))
	case "first", "last":
		next = 0
		if args.BoolProp("hasCount") {
			next = count - 1
		} else if unit == "last" {
			next = t.size - 1
		}
	case "start":
		if t.cols > 1 {
			next = rowStart
		} else {
			a.moveLineEdge(true, args.BoolProp("firstNonBlank"))
			return
		}
	case "end":
		if t.cols > 1 {
			next = rowEnd
		} else {
			a.moveLineEdge(false, false)
			return
		}
	case "half":
		next += step * max(1, t.rows/2) * t.cols
	case "screen":
		next += step * t.rows * t.cols
	case "viewport_top":
		if t.hasViewport && t.size > 0 {
			next = clampIdx(t.viewTop, t.size)
		} else {
			next = 0
		}
	case "viewport_mid":
		if t.hasViewport && t.size > 0 {
			vTop := clampIdx(t.viewTop, t.size)
			vBot := max(vTop, clampIdx(t.viewBottom, t.size))
			next = vTop + (vBot-vTop+1)/2
		} else {
			next = t.size / 2
		}
	case "viewport_bottom":
		if t.hasViewport && t.size > 0 {
			vTop := clampIdx(t.viewTop, t.size)
			next = max(vTop, clampIdx(t.viewBottom, t.size))
		} else {
			next = t.size - 1
		}
	}
	a.selectIndex(t, next)
}
