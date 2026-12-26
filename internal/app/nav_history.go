package app

import (
	"fmt"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/agents"
	"bright/internal/page/feed"
	"bright/internal/page/show"
	"bright/internal/page/tasks"
)

// --- Deep-Link Navigation & Dedicated History Stack ---

func (a *App) currentNavEntry() navEntry {
	rec, _ := a.focusedRecord()
	idx := 0
	switch a.ui.page {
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
	}
	cid := a.activeCustomPageID()
	return navEntry{page: a.ui.currentPage(), ref: rec.Ref(), idx: idx, showRef: sr, customPageID: cid}
}

func (a *App) pushNavHistory() {
	cur := a.currentNavEntry()
	if a.ui.navHistPos < len(a.ui.navHistory) {
		a.ui.navHistory = a.ui.navHistory[:a.ui.navHistPos]
	}
	if n := len(a.ui.navHistory); n > 0 && a.ui.navHistory[n-1].page == cur.page && a.ui.navHistory[n-1].ref == cur.ref && a.ui.navHistory[n-1].idx == cur.idx && a.ui.navHistory[n-1].customPageID == cur.customPageID {
		return
	}
	a.ui.navHistory = append(a.ui.navHistory, cur)
	if len(a.ui.navHistory) > 64 {
		a.ui.navHistory = a.ui.navHistory[len(a.ui.navHistory)-64:]
	}
	a.ui.navHistPos = len(a.ui.navHistory)
}

func (a *App) applyNavEntry(e navEntry) {
	a.ui.overlay = overlayNone
	a.ui.page = e.page
	switch e.page {
	case pageTasks:
		a.tell(pageTasks, tasks.SelectTask(e.idx))
	case pageAgents:
		a.tell(pageAgents, agents.Pane(e.idx))
	case pageShow:
		if !e.showRef.IsZero() {
			a.tell(pageShow, page.OpenRecord{Ref: e.showRef, Restore: true})
		}
	case pageCustom:
		if e.customPageID != "" {
			if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: e.customPageID}); ok {
				a.tell(pageCustom, page.Show{Record: rec})
			}
		}
	default:
		if f, _ := a.hostedFacts(); f.Cursor.InHistory {
			a.tellShown(page.Select{Index: e.idx})
		}
	}
}

func (a *App) navBack() bool {
	if a.ui.page == pageShow && a.showHasStack() {
		a.tell(pageShow, show.Pop())
		return true
	}
	if a.ui.navHistPos <= 0 || len(a.ui.navHistory) == 0 {
		a.setStatus("At start of navigation history", false)
		return false
	}
	// Save current location for forward navigation if at top of stack
	if a.ui.navHistPos == len(a.ui.navHistory) {
		a.ui.navHistory = append(a.ui.navHistory, a.currentNavEntry())
	}
	a.ui.navHistPos--
	a.applyNavEntry(a.ui.navHistory[a.ui.navHistPos])
	a.setStatus(fmt.Sprintf("History back -> %s", pageName(a.ui.page)), false)
	return true
}

func (a *App) navForward() bool {
	if a.ui.navHistPos+1 >= len(a.ui.navHistory) {
		a.setStatus("At end of navigation history", false)
		return false
	}
	a.ui.navHistPos++
	a.applyNavEntry(a.ui.navHistory[a.ui.navHistPos])
	a.setStatus(fmt.Sprintf("History forward -> %s", pageName(a.ui.page)), false)
	return true
}

func (a *App) focusFeedByPaneID(paneID string) {
	a.refreshCacheIfNeeded()
	a.openHostedPage(pageFeed, feed.FocusPane(paneID))
}

// deepLinkRecord goes to where a record is worked on: a pane on the Feed, a task on Tasks,
// a question on Questions, and anything else as itself.
func (a *App) deepLinkRecord(rec domain.Record) {
	a.pushNavHistory()
	switch rec.Kind {
	case "page":
		a.openCustomPage(rec.ID)
		return
	case "summary_report":
		srcKind := rec.StringProp("sourceKind")
		srcID := rec.StringProp("sourceId")
		paneID := rec.StringProp("paneId")
		if srcKind == "pane" || paneID != "" {
			if paneID == "" {
				paneID = srcID
			}
			a.focusFeedByPaneID(paneID)
			a.setStatus("Opened Feed for pane "+a.paneTitleByID(paneID)+" (ctrl+o back · v Agents)", false)
			return
		}
		if srcKind == "question" && srcID != "" {
			if q, ok := a.ui.cache.dotRecords[domain.Ref{Kind: "question", ID: srcID}]; ok {
				a.openQuestionsPageFor(q)
				return
			}
		}
		if srcKind != "" && srcID != "" {
			a.openRecordShow(domain.Ref{Kind: srcKind, ID: srcID})
			return
		}
		a.openRecordShow(rec.Ref())
	case "pane":
		a.focusFeedByPaneID(rec.ID)
		a.setStatus("Opened Feed for pane "+rec.Title()+" (ctrl+o back · v Agents)", false)
	case "turn":
		if pid := rec.StringProp("paneId"); pid != "" {
			a.focusFeedByPaneID(pid)
			return
		}
		a.ui.page = pageFeed
	case "question":
		a.openQuestionsPageFor(rec)
	case "task":
		a.openHostedPage(pageTasks, tasks.Open(rec.ID))
	default:
		a.openRecordShow(rec.Ref())
	}
}
