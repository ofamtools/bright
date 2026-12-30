package tasks

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-tui/value"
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
	case "list_row":
		if p.modal {
			return nil
		}
		effects := p.leaveInputsForClick()
		p.hubFocus, p.dockFocus, p.paneFilterFocus = false, false, false
		if in.ID != "" {
			p.selectListID(in.ID)
		} else {
			p.selectListAt(in.Index, s)
		}
		p.listsFocus = !in.Double
		return effects

	case "lists_toggle":
		return append(p.leaveInputsForClick(), p.command(page.Command{Name: "lists_toggle"}, s)...)

	case "list_new":
		return append(p.leaveInputsForClick(), p.command(page.Command{Name: "list_new"}, s)...)

	case "list_edit":
		return append(p.leaveInputsForClick(), p.command(page.Command{Name: "list_edit"}, s)...)

	case "list_pin":
		return append(p.leaveInputsForClick(), p.command(page.Command{Name: "list_toggle_pin"}, s)...)

	case "task_row":
		effects := p.leaveInputsForClick()
		if !p.modal {
			p.listsFocus = false
			p.hubFocus = false
			p.dockFocus = false
			p.paneFilterFocus = false
		}
		w, h, _ := p.oScroll.lastSize()
		p.jumpTo(in.Index, value.Size{W: w, H: h}, p.foldView(s), s)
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
		case "lists":
			if p.listsSidebarVisible(s) {
				p.listsFocus = true
				p.hubFocus = false
				p.dockFocus = false
				p.paneFilterFocus = false
			}
		case "tree":
			p.listsFocus = false
			p.hubFocus = false
			p.dockFocus = false
			p.paneFilterFocus = false
		case "hub":
			if p.canSplit(s) {
				p.listsFocus = false
				p.dockFocus = false
				p.hubFocus = true
				p.paneFilterFocus = false
			}
		case "dock":
			if p.activePanesDockVisible(s) {
				if !p.dockFocus {
					p.dockPrevHub = p.hubFocus
				}
				p.listsFocus = false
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
