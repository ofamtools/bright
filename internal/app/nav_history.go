package app

import (
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/show"
	"ofam.dev/mabuchii/internal/page/tasks"
)

// --- Deep-Link Navigation & Dedicated History Stack ---

// currentNavEntry is the place of the owner. While the list only previews a page, that is still
// the page before.
func (a *App) currentNavEntry() navEntry {
	if origin, previews := a.sideTabs.Origin(); previews {
		return origin.place
	}
	rec, _ := a.pageRecord()
	idx := 0
	switch a.ui.currentPage() {
	case pageTasks:
		idx = a.taskCursorIdx()
	case pageAgents:
		idx = a.agentPane()
	default:
		if f, _ := a.hostedFacts(); f.Cursor.InHistory {
			idx = f.Cursor.At
		}
	}
	var sr domain.Ref
	if a.ui.onPage(pageShow) {
		sr = a.showRef()
	} else if a.ui.onPage(pageRelease) {
		sr = a.shownRelease()
	} else if a.ui.onPage(pageProject) {
		sr = a.shownProject()
	}
	cid := a.activeCustomPageID()
	return navEntry{page: a.ui.currentPage(), ref: rec.Ref(), idx: idx, showRef: sr, customPageID: cid}
}

func (a *App) pushNavHistory() { a.trail.push(a.currentNavEntry()) }

func (a *App) applyNavEntry(e navEntry) {
	a.ui.setOverlay(overlayNone)
	a.ui.standOn(e.page)
	switch e.page {
	case pageTasks:
		a.tell(pageTasks, tasks.ReturnTo(e.ref, e.idx))
	case pageAgents:
		a.tell(pageAgents, agents.Pane(e.idx))
	case pageShow:
		if !e.showRef.IsZero() {
			a.tell(pageShow, page.OpenRecord{Ref: e.showRef, Restore: true})
		}
	case pageRelease, pageProject:
		a.tell(e.page, page.OpenRecord{Ref: e.showRef, Restore: true})
		a.tell(e.page, page.Select{Index: e.idx})
	case pageCustom, pageExtension:
		if a.showPageAgain(e.customPageID) {
			a.tellShown(page.Select{Index: e.idx})
		}
	default:
		if f, _ := a.hostedFacts(); f.Cursor.InHistory {
			a.tellShown(page.Select{Index: e.idx})
		}
	}
}

func (a *App) navBack() bool {
	from := a.currentPageToken()
	if a.ui.onPage(pageShow) && a.showHasStack() {
		a.tell(pageShow, show.Pop())
		return true
	}
	place, ok := a.trail.back(a.currentNavEntry)
	if !ok {
		a.ui.setStatus("At start of navigation history", false)
		return false
	}
	a.applyNavEntry(place)
	a.ui.setStatus(fmt.Sprintf("History back -> %s", pageName(a.ui.currentPage())), false)
	a.recordPageSwitch(from, a.currentPageToken())
	return true
}

func (a *App) navForward() bool {
	from := a.currentPageToken()
	place, ok := a.trail.forward()
	if !ok {
		a.ui.setStatus("At end of navigation history", false)
		return false
	}
	a.applyNavEntry(place)
	a.ui.setStatus(fmt.Sprintf("History forward -> %s", pageName(a.ui.currentPage())), false)
	a.recordPageSwitch(from, a.currentPageToken())
	return true
}

// deepLinkRecord goes to where a record is worked on, and remembers where it came from.
func (a *App) deepLinkRecord(rec domain.Record) {
	a.pushNavHistory()
	a.openHome(rec)
}
