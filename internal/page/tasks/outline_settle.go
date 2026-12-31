package tasks

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

func (p *Page) settleFull(w, h int, modalOpen bool, s page.Snapshot) []page.Effect {
	idx := p.index.of(s)
	p.settleLists(s)
	p.settleScreens(modalOpen, s)
	p.followActive(modalOpen, s)
	var fv taskFoldView
	if modalOpen && !p.twoScreens(s) {
		fv = p.coveredSettle.read(p.outlineStamp(s), func() taskFoldView { return p.foldViewFor(filterTasksByScope(allTasks(s), s, "", nil), true, s) })
	} else {
		fv = p.foldView(s)
	}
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
	size := value.Size{W: fr.list.W, H: fr.list.H}
	ol := p.layOut(size, fv, curIdx, modalOpen, render.Palette{}, s)
	p.oScroll.settle(heightsOf(ol), size, ol.pins)
	return effects
}

func (p *Page) settleModal(w, h int, s page.Snapshot) {
	p.area = render.Rect{W: w, H: h}
	p.settleLists(s)
	p.index.of(s)
	fv := p.foldView(s)
	tasks := fv.rows()
	p.gradient.step(s.Now(), tasksRunningGradientEnabled(s), tasksGradientSpeed(s), p.index.anyRunningPane(tasks))
	cur := p.b.at(len(tasks))
	p.b.selectAt(cur, len(tasks))
	if len(tasks) == 0 {
		p.oScroll.reset()
		return
	}
	_, size := p.modalBodyRects(render.Rect{W: w, H: h}, s)
	ol := p.layOut(value.Size{W: size.W, H: size.H}, fv, cur, false, render.Palette{}, s)
	p.oScroll.settle(heightsOf(ol), ol.size, ol.pins)
}

// selectOutline puts the cursor on row target. A step away from a task that goes on out of sight scrolls
// through that task first.
func (p *Page) selectOutline(target int, s page.Snapshot) {
	fv := p.foldView(s)
	tasks := fv.rows()
	if len(tasks) == 0 {
		p.b.selectAt(target, 0)
		p.oScroll.reset()
		return
	}
	cur := p.b.at(len(tasks))
	w, h, ok := p.oScroll.lastSize()
	if !ok {
		mw, mh, _ := s.MainSize()
		list := modalList(render.Rect{W: mw, H: mh})
		if !p.modal {
			list = p.frameOf(render.Rect{W: mw, H: mh}, tasks[cur], s).list
		}
		w, h = list.W, list.H
	}
	size := value.Size{W: w, H: h}
	if w > 0 && h > 0 {
		if ol := p.layOut(size, fv, cur, false, render.Palette{}, s); p.oScroll.nudge(heightsOf(ol), size, ol.pins, target) {
			return
		}
	}
	p.jumpTo(target, size, fv, s)
}

// wheelPast scrolls the outline on past its last task. Any other turn of the wheel is a step of the cursor,
// which the shell makes.
func (p *Page) wheelPast(lines int, s page.Snapshot) {
	w, h, ok := p.oScroll.lastSize()
	if !ok || lines <= 0 || p.b.isEditing() || !p.modal && (p.dockFocused(s) || p.hubFocused(s)) {
		return
	}
	fv := p.foldView(s)
	if n := len(fv.rows()); n > 0 && p.b.at(n) == n-1 {
		size := value.Size{W: w, H: h}
		ol := p.layOut(size, fv, n-1, false, render.Palette{}, s)
		p.oScroll.scrollPast(heightsOf(ol), size, ol.pins, lines)
	}
}

// jumpTo puts the cursor on row target, in a list of this size.
func (p *Page) jumpTo(target int, size value.Size, fv taskFoldView, s page.Snapshot) {
	n := len(fv.rows())
	if n > 0 {
		target = clamp(target, n)
	}
	p.b.selectAt(target, n)
	if n == 0 {
		p.oScroll.reset()
	} else if size.W > 0 && size.H > 0 {
		ol := p.layOut(size, fv, target, false, render.Palette{}, s)
		p.oScroll.settle(heightsOf(ol), size, ol.pins)
	}
}
