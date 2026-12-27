package tasks

import (
	"bright/internal/page"
	"bright/internal/render"
)

func (p *Page) settleFull(w, h int, modalOpen bool, s page.Snapshot) []page.Effect {
	idx := p.index.of(s)
	p.settleScreens(modalOpen, s)
	p.followActive(modalOpen, s)
	base := p.baseTasks(s)
	if modalOpen && !p.twoScreens(s) {
		base = filterTasksByScope(allTasks(s), s, "", nil)
	}
	fv := p.foldViewFor(base, modalOpen, s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	p.gradient.step(s.Now(), tasksRunningGradientEnabled(s) && !modalOpen, tasksGradientSpeed(s), p.index.anyRunningPane(tasks))
	curIdx := p.at(len(tasks))
	if !p.screens.isCovered() {
		p.b.selectAt(curIdx, len(tasks))
	}
	split := p.canSplit(s)
	if !split {
		p.hubFocus = false
		p.paneFilterFocus = false
	}
	if !p.canFocusPaneFilter(s) {
		p.paneFilterFocus = false
	}
	var effects []page.Effect
	if p.composing != "" && (!split || len(tasks) == 0 || tasks[curIdx].ID != p.composing) {
		effects = append(effects, p.stopHubInput()...)
	}
	if p.jumping != "" && (!split || len(tasks) == 0 || p.pageKey(tasks[curIdx].ID) != p.jumping) {
		effects = append(effects, p.stopJump()...)
	}
	p.area = render.Rect{W: w, H: h}
	p.settleDock(p.mainBody(s).H, s)
	fr := p.frameOf(p.area, p.focusedTask(tasks), s)
	bodyH, outlineW := fr.list.H, fr.list.W
	if fr.hasHub {
		p.hubRect = fr.hub
		if len(tasks) > 0 {
			if cur := tasks[curIdx]; p.drawerTask != cur.ID {
				p.drawerTask, p.drawerTop = cur.ID, 0
			}
			if p.useGroupedLanesHub(s) {
				p.settleLanesHub(fr.hub, tasks[curIdx], idx[tasks[curIdx].ID], s)
			} else {
				p.settleHub(fr.hub, tasks[curIdx], idx[tasks[curIdx].ID], s)
			}
		}
	}
	if len(tasks) == 0 {
		p.oScroll.reset()
		return effects
	}
	outlineRect := render.Rect{W: outlineW, H: bodyH}
	spans, total, caretRow := p.measureOutline(outlineRect, tasks, curIdx, idx, fv, folding, split, modalOpen, s)
	cur := tasks[curIdx]
	editing := p.b.editingTask(cur.ID) && !modalOpen
	reserve, pinned := stickyCallbacks(tasks, spans, fv, curIdx, bodyH, tasksStickyAncestors(s) && !modalOpen)
	p.oScroll.settle(spans, total, curIdx, cur.ID, bodyH, outlineW, editing, caretRow, reserve, pinned)
	return effects
}

func (p *Page) selectOutline(target int, s page.Snapshot) {
	if p.modal {
		p.selectModalOutline(target, s)
		return
	}
	p.selectFullOutline(target, s)
}

func (p *Page) selectFullOutline(target int, s page.Snapshot) {
	idx := p.index.of(s)
	fv := p.foldView(s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	if len(tasks) == 0 {
		p.b.selectAt(target, 0)
		p.oScroll.reset()
		return
	}
	curIdx := p.b.at(len(tasks))
	split := p.canSplit(s)
	outlineW, bodyH, ok := p.oScroll.lastSize()
	if !ok {
		mw, mh, _ := s.MainSize()
		fr := p.frameOf(render.Rect{W: mw, H: mh}, tasks[curIdx], s)
		outlineW, bodyH = fr.list.W, fr.list.H
	}
	if outlineW > 0 && bodyH > 0 {
		outlineRect := render.Rect{W: outlineW, H: bodyH}
		spans, total, _ := p.measureOutline(outlineRect, tasks, curIdx, idx, fv, folding, split, false, s)
		if p.oScroll.trySubScroll(spans, total, curIdx, tasks[curIdx].ID, target, bodyH, outlineW) {
			return
		}
	}
	nextIdx := clamp(target, len(tasks))
	p.b.selectAt(nextIdx, len(tasks))
	if outlineW > 0 && bodyH > 0 {
		outlineRect := render.Rect{W: outlineW, H: bodyH}
		spans, total, caretRow := p.measureOutline(outlineRect, tasks, nextIdx, idx, fv, folding, split, false, s)
		cur := tasks[nextIdx]
		reserve, pinned := stickyCallbacks(tasks, spans, fv, nextIdx, bodyH, tasksStickyAncestors(s))
		p.oScroll.settle(spans, total, nextIdx, cur.ID, bodyH, outlineW, p.b.editingTask(cur.ID), caretRow, reserve, pinned)
	}
}

func (p *Page) selectModalOutline(target int, s page.Snapshot) {
	fv := p.foldView(s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	if len(tasks) == 0 {
		p.b.selectAt(target, 0)
		p.oScroll.reset()
		return
	}
	curIdx := p.b.at(len(tasks))
	iw, listAvail, ok := p.oScroll.lastSize()
	if !ok {
		mw, mh, _ := s.MainSize()
		iw = max(12, mw-4)
		listAvail = max(1, mh-5)
	}
	if iw > 0 && listAvail > 0 {
		spans, total, _ := p.measureModal(iw, listAvail, tasks, curIdx, fv, folding, s)
		if p.oScroll.trySubScroll(spans, total, curIdx, tasks[curIdx].ID, target, listAvail, iw) {
			return
		}
	}
	nextIdx := clamp(target, len(tasks))
	p.b.selectAt(nextIdx, len(tasks))
	if iw > 0 && listAvail > 0 {
		spans, total, caretRow := p.measureModal(iw, listAvail, tasks, nextIdx, fv, folding, s)
		cur := tasks[nextIdx]
		reserve, pinned := stickyCallbacks(tasks, spans, fv, nextIdx, listAvail, tasksStickyAncestors(s))
		p.oScroll.settle(spans, total, nextIdx, cur.ID, listAvail, iw, p.b.editingTask(cur.ID), caretRow, reserve, pinned)
	}
}
