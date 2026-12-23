package app

import (
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/textedit"
)

const maxCount = 999999

func (a *App) resetPrefixes() {
	a.ui.vimCount = 0
	a.ui.winPrefixPending = false
	a.keymap.Reset()
}

// Digits belong to an open chord first (g 2, F 0), then to a motion.
func (a *App) resolveKey(k keymap.Key) bool {
	if a.inputMode() != "insert" && a.keymap.Pending() == "" && len(k.Name) == 1 && k.Name[0] >= '0' && k.Name[0] <= '9' {
		d := int(k.Name[0] - '0')
		if d > 0 || a.ui.vimCount > 0 {
			a.ui.vimCount = min(maxCount, a.ui.vimCount*10+d)
			return true
		}
	}
	res := a.keymap.Feed(k.Name, a.currentFacts())
	if res.Pending {
		return true
	}
	count := a.takeVimCount(0)
	if res.Matched {
		args := res.Binding.Args
		if res.Binding.Action == "ui.motion" && count > 0 {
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

func (a *App) inputMode() string {
	if a.ui.overlay != overlayNone {
		if a.ui.overlayInsert {
			return "insert"
		}
		return "picker"
	}
	if a.ui.searchEditing {
		return "insert"
	}
	if a.prototypeLive() {
		return "live"
	}
	return a.ui.majorMode
}

func (a *App) inputBuffer() *textedit.Buffer {
	switch a.ui.overlay {
	case overlayForm:
		if a.ui.form != nil {
			if a.ui.form.dropdown != nil {
				return a.ui.form.dropdown.filterBuffer()
			}
			if a.ui.form.editingText {
				return a.ui.form.editBuf
			}
		}
	case overlayInput:
		if a.ui.dialog != nil {
			return a.ui.dialog.buf
		}
	case overlayPalette, overlayActions, overlayPicker:
		return a.ui.overlayBuf
	case overlayTasks:
		if a.ui.taskEditing {
			return a.ui.taskEditBuf
		}
	case overlayNone:
		switch {
		case a.ui.searchEditing:
			return a.activeSearchBuf()
		case a.ui.composingTask != "":
			return a.ui.taskHubBuf
		case a.ui.taskEditing:
			return a.ui.taskEditBuf
		case a.ui.page == pageQuestions && a.ui.qEditing:
			return a.ui.qEditBuf
		case a.ui.page == pageFeed:
			return a.ui.composerBuf
		}
	}
	return nil
}

func (a *App) afterInput(buf *textedit.Buffer) {
	switch {
	case buf == a.ui.taskHubBuf:
		a.ui.hubHistoryIdx = len(a.ui.hubHistory)
	case buf == a.ui.composerBuf:
		a.ui.composerHistIdx = len(a.ui.composerHistory)
		if !a.ui.pasting {
			a.saveComposerDraft()
		}
	case buf == a.ui.overlayBuf:
		a.ui.overlayIdx = 0
	case buf == a.ui.dataSearchBuf:
		a.ui.dataRowIdx = 0
	case buf == a.ui.cfgSearchBuf:
		a.ui.cfgRowIdx = 0
	case a.ui.form != nil && a.ui.form.dropdown != nil && buf == a.ui.form.dropdown.filterBuffer():
		a.ui.form.dropdown.resetCursor()
	}
}

func (a *App) applyReadline(op string) {
	buf := a.inputBuffer()
	if buf == nil {
		return
	}
	if op == "previous" || op == "next" {
		delta := 1
		if op == "previous" {
			delta = -1
		}
		switch {
		case buf == a.ui.composerBuf:
			a.composerHistoryStep(delta)
		case buf == a.ui.taskHubBuf:
			a.hubHistoryStep(delta)
		case buf == a.ui.overlayBuf || (a.ui.form != nil && a.ui.form.dropdown != nil && buf == a.ui.form.dropdown.filterBuffer()):
			a.moveCursor(delta)
		}
		return
	}
	if op == "backspace" && buf == a.ui.taskEditBuf && buf.Len() == 0 {
		a.mergeBlankTask()
		return
	}
	if buf.ApplyReadline(op) {
		a.afterInput(buf)
	}
}

// The same target describes the selected record for motion and for binding guards.
type motionTarget struct {
	index            *int
	get              func() int
	set              func(int)
	size, rows, cols int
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
	sw, h := a.screen.Size()
	body := max(4, h-2)
	u := a.ui
	list := func(idx *int, n, rows int) motionTarget {
		return motionTarget{index: idx, size: n, rows: max(1, rows), cols: 1}
	}
	box := a.modalBox(render.Rect{X: 0, Y: 1, W: sw, H: body})
	boxH := box.H
	switch u.overlay {
	case overlayForm:
		if u.form != nil {
			if dd := u.form.dropdown; dd != nil {
				return motionTarget{get: dd.cursor, set: dd.setCursor, size: dd.itemCount(), rows: max(1, boxH-9), cols: 1}
			}
			if !u.form.editingText {
				return list(&u.form.fieldIdx, len(u.form.fields), max(1, boxH-10))
			}
		}
		return motionTarget{}
	case overlayPalette, overlayActions:
		return list(&a.ui.overlayIdx, len(a.overlayActionsList(facts)), max(1, boxH-10))
	case overlayHelp:
		return list(&a.ui.overlayIdx, len(a.helpBindings(facts)), max(1, boxH-9))
	case overlayPicker:
		return list(&a.ui.overlayIdx, len(a.filteredPickerItems()), max(1, boxH-10))
	case overlayConfirm:
		if u.confirm != nil {
			return motionTarget{get: u.confirm.choice, set: u.confirm.setChoice, size: 2, rows: 2, cols: 1}
		}
		return motionTarget{}
	case overlayInput:
		if u.dialog != nil && !u.overlayInsert {
			ctxLines := a.inputDialogContextLines(u.dialog, max(box.W-4, 16))
			if len(ctxLines) > 0 {
				return list(&u.dialog.bodyScroll, len(ctxLines), max(1, boxH/3))
			}
		}
		return motionTarget{}
	case overlayTasks:
		if !u.taskEditing {
			return list(&a.ui.taskIdx, len(a.ui.cache.tasks), max(1, boxH-6))
		}
		return motionTarget{}
	}
	if a.hubFocused() {
		tk, _ := a.hubTask()
		return list(&u.taskHubIdx, len(a.hubRows(tk)), max(1, body-8))
	}
	if a.taskFocusActive() {
		return list(&a.ui.taskIdx, len(a.visibleTasks()), body-4)
	}
	switch u.page {
	case pageFocus:
		return list(&a.ui.focusIdx, len(a.focusItems()), body-8)
	case pageFeed:
		if u.feedSignalsView {
			return list(&a.ui.feedIdx, len(a.feedSignalRecords()), body-12)
		}
		return list(&a.ui.feedIdx, len(a.filteredTurns()), (body-10)/5)
	case pageAgents:
		panes := a.visibleWorkspacePanes()
		n := len(panes)
		if u.agentContextFocus && n > 0 {
			p := panes[clampIdx(u.agentIdx, n)]
			return list(&a.ui.agentContextIdx, len(a.artifactsForPaneOrTask(p.ID, p.TaskID)), body-10)
		}
		t := list(&a.ui.agentIdx, n, 1)
		if !u.agentZoom {
			switch u.muxLayout {
			case "grid":
				t.cols = 2
				t.rows = max(1, (body-3)/10)
			case "columns":
				t.cols = max(1, min(n, 4))
			}
		}
		return t
	case pagePipelines:
		if u.pipeFocusSteps {
			return list(&a.ui.pipeStepIdx, len(a.stepsForSelectedPipeline()), body-12)
		}
		if n := len(a.runsForSelectedPipeline()); n > 0 {
			return list(&a.ui.pipeRunIdx, n, body-12)
		}
		return list(&a.ui.pipeIdx, len(u.cache.pipelines), body-12)
	case pageData:
		if u.dataSidebar {
			return list(&a.ui.dataKindIdx, len(a.dataKinds()), body-4)
		}
		return list(&a.ui.dataRowIdx, len(u.cache.dataRows), body-7)
	case pageConfig:
		return list(&a.ui.cfgRowIdx, len(a.configTabRows()), body-5)
	case pageToday:
		return list(&a.ui.todayIdx, len(a.todayTasksForDate(a.activeTodayDate())), body-6)
	case pageSchedules:
		return list(&a.ui.schedIdx, len(a.scheduleMonitorRows()), body-8)
	case pageQuestions:
		if u.qSidebarFocus {
			return list(&a.ui.qGroupIdx, len(a.questionGroups()), body-6)
		}
		if g, ok := a.activeQuestionGroup(); ok {
			// Questions + 1 bottom Submit All button row
			return list(&a.ui.qItemIdx, len(g.questions)+1, max(1, (body-6)/5))
		}
		return motionTarget{}
	case pagePrototypes:
		return a.prototypeTarget(body)
	case pageShow:
		return list(&a.ui.showIdx, len(a.showPageItems()), body-8)
	case pageCustom:
		if rec, ok := a.activeCustomPage(); ok {
			sw, _ := a.screen.Size()
			n := len(a.customPageRenderedLines(rec, max(20, sw-6), a.ui.cache.palette))
			return list(&a.ui.customPageScroll, max(1, n), max(1, body-4))
		}
		return motionTarget{}
	}
	return motionTarget{}
}

func (a *App) moveCursor(delta int) {
	t := a.motionTarget(a.baseFacts())
	if motionTargetHasCursor(t) {
		a.selectIndex(t, motionTargetPos(t)+delta)
	}
}

func (a *App) selectIndex(t motionTarget, idx int) {
	clamped := clampIdx(idx, t.size)
	if t.set != nil {
		t.set(clamped)
	} else {
		*t.index = clamped
	}
	if t.index == &a.ui.dataKindIdx {
		a.ui.dataRowIdx = 0
	}
	if t.index == &a.ui.qGroupIdx {
		a.ui.qItemIdx = 0
		a.ui.qScroll = 0
	}
}

func cycle(index, step, n int) int { return ((index+step)%n + n) % n }

func (a *App) moveColumn(step int) {
	if a.ui.overlay == overlayPicker && a.ui.picker != nil && !a.ui.overlayInsert {
		if step > 0 {
			a.drillPicker(false)
		} else if step < 0 {
			a.popPicker()
		}
		return
	}
	if a.ui.overlay == overlayForm && a.ui.form != nil && a.ui.form.dropdown == nil && !a.ui.form.editingText {
		a.adjustField(step)
		return
	}
	if a.ui.overlay == overlayConfirm && a.ui.confirm != nil {
		a.ui.confirm.setChoice(a.ui.confirm.choice() + step)
		return
	}
	if a.ui.overlay != overlayNone {
		return
	}
	switch a.ui.page {
	case pageFeed:
		if !a.ui.feedSignalsView {
			if rec, ok := a.focusedRecord(); ok && rec.Kind == "turn" {
				a.pageFeedCardTurn(rec, step)
			}
		}
	case pageTasks:
		a.ui.taskHubFocus = step > 0 && a.hubSplit()
	case pageData:
		a.ui.dataSidebar = step < 0
	case pageConfig:
		a.ui.cfgTabIdx = cycle(a.ui.cfgTabIdx, step, 7)
		a.ui.cfgRowIdx = 0
	case pageQuestions:
		a.questionHorizontal(step)
	case pagePrototypes:
		a.prototypes.stepSkill(step)
	case pagePipelines:
		if n := len(a.ui.cache.pipelines); n > 0 {
			a.ui.pipeIdx = cycle(a.ui.pipeIdx, step, n)
			a.ui.pipeRunIdx = 0
			a.ui.pipeStepIdx = 0
		}
	case pageAgents:
		if !a.ui.agentContextFocus {
			a.moveCursor(step)
		}
	}
}

func (a *App) applyMotion(args domain.Record) {
	count := max(1, min(args.IntProp("count"), maxCount))
	step := args.IntProp("delta") * count
	unit := args.StringProp("unit")
	buf := a.inputBuffer()
	if buf != nil && (a.ui.overlay == overlayInput || (buf == a.ui.composerBuf && !a.ui.feedSignalsView && !a.tasksModalOpen() && buf.Len() > 0)) {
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
			buf.HandleVimMotion(key, max(step, -step))
			return
		}
	}
	if unit == "group" {
		a.moveGroup(step)
		return
	}
	// Detached pane scrollback on Agents page (pgup/pgdn, ctrl+u/ctrl+d, ctrl+b/ctrl+f;
	// up == back into history, down == forward toward live bottom).
	if a.ui.overlay == overlayNone && a.ui.page == pageAgents && !a.ui.agentContextFocus && a.ui.majorMode != "terminal" {
		if paneID, paneRows, ok := a.focusedDetachedAgentPane(); ok {
			switch unit {
			case "half":
				a.scrollPaneBy(paneID, -step*max(1, paneRows/2))
				return
			case "screen":
				a.scrollPaneBy(paneID, -step*max(1, paneRows-1))
				return
			case "last":
				if a.ui.paneScrolls[paneID] > 0 {
					a.ui.paneScrolls[paneID] = 0
					return
				}
			case "first":
				if a.ui.paneScrolls[paneID] > 0 && a.ui.paneScrollMax[paneID] > 0 {
					a.ui.paneScrolls[paneID] = a.ui.paneScrollMax[paneID]
					return
				}
			}
		}
	}
	t := a.motionTarget(a.baseFacts())
	if !motionTargetHasCursor(t) {
		return
	}
	pos := clampIdx(motionTargetPos(t), t.size)
	rowStart := pos - pos%t.cols
	rowEnd := min(t.size-1, rowStart+t.cols-1)
	next := pos
	switch unit {
	case "item", "row":
		next = pos + step
		if t.cols > 1 && a.ui.muxLayout == "grid" {
			row := clampIdx(pos/t.cols+step, (t.size+t.cols-1)/t.cols)
			next = row*t.cols + pos%t.cols
		}
	case "column":
		if t.cols == 1 {
			a.moveColumn(step)
			return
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
		next = 0
		if t.cols > 1 {
			next = rowStart
		}
	case "end":
		next = t.size - 1
		if t.cols > 1 {
			next = rowEnd
		}
	case "half":
		next += step * max(1, t.rows/2) * t.cols
	case "screen":
		next += step * t.rows * t.cols
	case "viewport_top":
		next = 0
	case "viewport_mid":
		next = t.size / 2
	case "viewport_bottom":
		next = t.size - 1
	}
	a.selectIndex(t, next)
}
