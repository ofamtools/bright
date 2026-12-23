package app

import (
	"fmt"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/agents"
)

// --- Deep-Link Navigation & Dedicated History Stack ---

func (a *App) currentNavEntry() navEntry {
	rec, _ := a.focusedRecord()
	idx := 0
	switch a.ui.page {
	case pageFeed:
		idx = a.ui.feedIdx
	case pageTasks:
		idx = a.ui.taskIdx
	case pageAgents:
		idx = a.agentPane()
	default:
		if f, _ := a.hostedFacts(); f.Cursor.InHistory {
			idx = f.Cursor.At
		}
	}
	return navEntry{page: a.ui.page, ref: rec.Ref(), idx: idx, showRef: a.ui.showRef}
}

func (a *App) pushNavHistory() {
	cur := a.currentNavEntry()
	if a.ui.navHistPos < len(a.ui.navHistory) {
		a.ui.navHistory = a.ui.navHistory[:a.ui.navHistPos]
	}
	if n := len(a.ui.navHistory); n > 0 && a.ui.navHistory[n-1].page == cur.page && a.ui.navHistory[n-1].ref == cur.ref && a.ui.navHistory[n-1].idx == cur.idx {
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
	case pageFeed:
		a.ui.feedIdx = e.idx
	case pageTasks:
		a.ui.taskIdx = e.idx
	case pageAgents:
		a.tell(pageAgents, agents.Pane(e.idx))
	case pageShow:
		if !e.showRef.IsZero() {
			a.ui.showRef = e.showRef
			a.ui.cache.showLoaded = false
		}
	default:
		if f, _ := a.hostedFacts(); f.Cursor.InHistory {
			a.tellShown(page.Select{Index: e.idx})
		}
	}
}

func (a *App) navBack() bool {
	if a.ui.page == pageShow && len(a.ui.showStack) > 0 {
		a.popRecordShow()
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
	a.setStatus(fmt.Sprintf("History back -> %s", a.ui.page), false)
	return true
}

func (a *App) navForward() bool {
	if a.ui.navHistPos+1 >= len(a.ui.navHistory) {
		a.setStatus("At end of navigation history", false)
		return false
	}
	a.ui.navHistPos++
	a.applyNavEntry(a.ui.navHistory[a.ui.navHistPos])
	a.setStatus(fmt.Sprintf("History forward -> %s", a.ui.page), false)
	return true
}

func (a *App) focusFeedByPaneID(paneID string) {
	a.ui.page = pageFeed
	a.ui.feedSignalsView = false
	a.ui.feedUnreadOnly = false
	a.ui.feedStarredOnly = false
	a.ui.feedActiveOnly = false
	a.ui.feedLiveOnly = false
	a.ui.feedTaskOnly = false
	a.refreshCacheIfNeeded()
	turns := a.filteredTurns()
	for i, tr := range turns {
		if tr.StringProp("paneId") == paneID {
			a.ui.feedIdx = i
			return
		}
	}
	a.ui.feedIdx = 0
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
		a.ui.page = pageTasks
		a.ui.taskTodayOnly = false
		a.ui.taskView = 0
		for i, tk := range a.ui.cache.tasks {
			if tk.ID == rec.ID {
				a.ui.taskIdx = i
				break
			}
		}
	default:
		a.openRecordShow(rec.Ref())
	}
}
