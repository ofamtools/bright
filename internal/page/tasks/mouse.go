package tasks

import (
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

func (p *Page) leaveInputsForClick() []page.Effect {
	var effects []page.Effect
	if p.b.isEditing() {
		effects = append(effects, p.b.commitEdit()...)
	}
	if !p.modal && p.composing != "" {
		effects = append(effects, p.stopHubInput()...)
	}
	if !p.modal && p.jumping != "" {
		effects = append(effects, p.stopJump()...)
	}
	return effects
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "task_row":
		effects := p.leaveInputsForClick()
		if !p.modal {
			p.hubFocus = false
			p.dockFocus = false
			p.paneFilterFocus = false
		}
		p.selectTaskRowByClick(in.Index, s)
		if in.Double && p.twoScreens(s) {
			state := "expand"
			if in.ID == p.openedTask(s) {
				state = "collapse"
			}
			if more, done := p.foldOnScreen(state, in.ID, s); done {
				effects = append(effects, more...)
			}
		}
		return effects

	case "all_tasks":
		return append(p.leaveInputsForClick(), p.leaveList(s)...)

	case "today_toggle":
		if p.modal {
			return nil
		}
		effects := p.leaveInputsForClick()
		p.hubFocus = false
		p.dockFocus = false
		p.paneFilterFocus = false
		return append(effects, p.toggleToday(s)...)

	case "today_tab":
		if p.modal {
			return nil
		}
		effects := p.leaveInputsForClick()
		p.hubFocus = false
		p.dockFocus = false
		p.paneFilterFocus = false
		return append(effects, p.cycleTodayView(in.ID, s)...)

	case "hub_tab":
		if p.modal || !p.canSplit(s) {
			return nil
		}
		tabIdx := -1
		if in.ID != "" {
			tabIdx = slices.Index(taskTabs, strings.ToLower(in.ID))
		}
		if tabIdx < 0 && in.Index >= 0 && in.Index < len(taskTabs) {
			tabIdx = in.Index
		}
		if tabIdx < 0 {
			return nil
		}
		effects := p.leaveInputsForClick()
		p.dockFocus = false
		p.hubFocus = true
		p.paneFilterFocus = false
		p.hubTab = tabIdx
		p.focusHubRow(0)
		if tk, ok := p.hubTask(s); ok {
			p.followHubRow(p.hubRows(tk, s), s)
		}
		return effects

	case "hub_row":
		if p.modal || !p.canSplit(s) {
			return nil
		}
		effects := p.leaveInputsForClick()
		p.dockFocus = false
		p.hubFocus = true
		p.paneFilterFocus = false
		if tk, ok := p.hubTask(s); ok {
			rows := p.hubRows(tk, s)
			p.focusHubRow(clamp(in.Index, len(rows)))
			p.followHubRow(rows, s)
		}
		return effects

	case "dock_row":
		if p.modal || !p.activePanesDockVisible(s) {
			return nil
		}
		effects := p.leaveInputsForClick()
		rows := p.activePaneRows(s)
		if !p.dockFocus {
			p.dockPrevHub = p.hubFocus
		}
		p.dockFocus = true
		p.paneFilterFocus = false
		p.dockIdx = clamp(in.Index, len(rows))
		p.settleDock(p.mainBody(s).H, s)
		return effects

	case "region":
		if p.modal {
			return nil
		}
		effects := p.leaveInputsForClick()
		switch in.ID {
		case "tree":
			p.hubFocus = false
			p.dockFocus = false
			p.paneFilterFocus = false
		case "hub":
			if p.canSplit(s) {
				p.dockFocus = false
				p.hubFocus = true
				p.paneFilterFocus = false
			}
		case "dock":
			if p.activePanesDockVisible(s) {
				if !p.dockFocus {
					p.dockPrevHub = p.hubFocus
				}
				p.dockFocus = true
				p.paneFilterFocus = false
				rows := p.activePaneRows(s)
				p.dockIdx = clamp(p.dockIdx, len(rows))
			}
		}
		return effects

	case "term":
		return p.clickTerm(in.ID, s)
	}
	return nil
}

func (p *Page) selectTaskRowByClick(target int, s page.Snapshot) {
	fv := p.foldView(s)
	tasks := fv.rows()
	if len(tasks) == 0 {
		p.b.selectAt(target, 0)
		p.oScroll.reset()
		return
	}
	nextIdx := clamp(target, len(tasks))
	p.b.selectAt(nextIdx, len(tasks))
	folding := p.foldingEnabled(s)
	cur := tasks[nextIdx]
	if p.modal {
		if iw, listAvail, ok := p.oScroll.lastSize(); ok && iw > 0 && listAvail > 0 {
			spans, total, caretRow := p.measureModal(iw, listAvail, tasks, nextIdx, fv, folding, s)
			reserve, pinned := stickyCallbacks(tasks, spans, fv, nextIdx, listAvail, tasksStickyAncestors(s))
			p.oScroll.settle(spans, total, nextIdx, cur.ID, listAvail, iw, false, caretRow, reserve, pinned)
		}
		return
	}
	if outlineW, bodyH, ok := p.oScroll.lastSize(); ok && outlineW > 0 && bodyH > 0 {
		idx := p.index.of(s)
		split := p.canSplit(s)
		outlineRect := render.Rect{W: outlineW, H: bodyH}
		spans, total, caretRow := p.measureOutline(outlineRect, tasks, nextIdx, idx, fv, folding, split, false, s)
		reserve, pinned := stickyCallbacks(tasks, spans, fv, nextIdx, bodyH, tasksStickyAncestors(s))
		p.oScroll.settle(spans, total, nextIdx, cur.ID, bodyH, outlineW, false, caretRow, reserve, pinned)
	}
}

func (p *Page) clickTerm(paneID string, s page.Snapshot) []page.Effect {
	if p.modal || paneID == "" {
		return nil
	}
	effects := p.leaveInputsForClick()
	if p.canSplit(s) {
		if tk, ok := p.hubTask(s); ok {
			rows := p.hubRows(tk, s)
			if idx := slices.IndexFunc(rows, func(r domain.Record) bool { return hubPaneID(r) == paneID }); idx >= 0 {
				p.dockFocus = false
				p.hubFocus = true
				p.paneFilterFocus = false
				p.focusHubRow(idx)
				p.followHubRow(rows, s)
				return effects
			}
			groups := p.index.of(s)[tk.ID]
			if slices.ContainsFunc(groups[1], func(r domain.Record) bool { return r.ID == paneID }) {
				p.dockFocus = false
				p.hubFocus = true
				p.paneFilterFocus = false
				p.hubTab = 2
				paneRows := p.hubRows(tk, s)
				if idx := slices.IndexFunc(paneRows, func(r domain.Record) bool { return r.Kind == "pane" && r.ID == paneID }); idx >= 0 {
					p.focusHubRow(idx)
					p.followHubRow(paneRows, s)
				} else {
					p.focusHubRow(0)
				}
				return effects
			}
		}
	}
	if p.activePanesDockVisible(s) {
		rows := p.activePaneRows(s)
		if idx := slices.IndexFunc(rows, func(r activePaneRow) bool { return r.pane.ID == paneID }); idx >= 0 {
			if !p.dockFocus {
				p.dockPrevHub = p.hubFocus
			}
			p.dockFocus = true
			p.paneFilterFocus = false
			p.dockIdx = idx
			p.settleDock(p.mainBody(s).H, s)
			return effects
		}
	}
	if p.canSplit(s) {
		p.dockFocus = false
		p.hubFocus = true
		p.paneFilterFocus = false
	}
	return effects
}
