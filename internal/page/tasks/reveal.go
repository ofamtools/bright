package tasks

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// reveal puts the cursor on a task, or on a record of a task in its hub, such as a lane. It
// leaves the Today filter and the view that hide it, opens the parents that fold it away,
// and keeps it listed under a search or a scope until the cursor goes elsewhere.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	if rec.Kind == "checklist" {
		p.selectListID(rec.ID)
		p.hubFocus, p.dockFocus, p.paneFilterFocus = false, false, false
		p.listsFocus = p.listsSidebarVisible(s)
		return
	}
	taskID := rec.ID
	if rec.Kind != "task" {
		taskID = rec.StringProp("taskId")
	}
	if taskID == "" {
		return
	}
	if rec.Kind == "task" {
		p.selectListID(domain.TaskChecklistID(rec))
	} else if tk, ok := taskByID(allTasks(s), taskID); ok {
		p.selectListID(domain.TaskChecklistID(tk))
	}
	p.todayOnly, p.todayView, p.view, p.revealedID = false, "", 0, taskID
	p.listsFocus, p.hubFocus, p.dockFocus, p.paneFilterFocus = false, false, false, false
	p.expandAncestors(taskID, allTasks(s))
	p.bringHome(taskID, s)
	p.b.selectByID(p.visible(s), taskID)
	if rec.Kind == "task" {
		return
	}
	tk, ok := taskByID(allTasks(s), taskID)
	if !ok {
		return
	}
	p.openDrawer(s)
	was := p.hubTab
	p.hubFocus = true
	for tab := range taskTabs {
		p.hubTab = tab
		p.turnToRow(tk, rec, s)
		for i, row := range p.hubRows(tk, s) {
			if row.Ref() == rec.Ref() {
				p.focusHubRow(i)
				return
			}
		}
	}
	p.hubTab, p.hubFocus = was, false
}
