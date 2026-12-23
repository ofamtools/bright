package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/vt"
)

func (a *App) isSummaryIgnoredCached(sourceKind, sourceID string) bool {
	kind := strings.ToLower(strings.TrimSpace(sourceKind))
	id := strings.ToLower(strings.TrimSpace(sourceID))
	for _, s := range a.ui.cache.settings {
		switch s.ID {
		case "summary.ignored_types":
			for _, part := range strings.Split(s.StringProp("value"), ",") {
				if strings.ToLower(strings.TrimSpace(part)) == kind && kind != "" {
					return true
				}
			}
		case "summary.ignored_sources":
			if kind != "" && id != "" {
				want := kind + ":" + id
				for _, part := range strings.Split(s.StringProp("value"), ",") {
					if strings.ToLower(strings.TrimSpace(part)) == want {
						return true
					}
				}
			}
		}
	}
	return false
}

func (a *App) projectLabelForRecord(rec domain.Record) (string, string) {
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		if proj, ok := a.projectByID(pid); ok {
			return proj.ID, proj.Title()
		}
		return pid, pid
	}
	if projs := a.ui.cache.itemProjs[rec.Ref()]; len(projs) > 0 {
		return projs[0].ID, projs[0].Title()
	}
	if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
		if projs := a.ui.cache.itemProjs[domain.Ref{Kind: "task", ID: tid}]; len(projs) > 0 {
			return projs[0].ID, projs[0].Title()
		}
	}
	if pid := strings.TrimSpace(rec.StringProp("paneId")); pid != "" {
		if projs := a.ui.cache.itemProjs[domain.Ref{Kind: "pane", ID: pid}]; len(projs) > 0 {
			return projs[0].ID, projs[0].Title()
		}
	}
	return "", "Unassigned Project"
}

func (a *App) runningServices() []domain.Record {
	var out []domain.Record
	for _, s := range a.ui.cache.services {
		if strings.EqualFold(s.StringProp("status"), "running") {
			out = append(out, s)
		}
	}
	return out
}

func (a *App) runningServicesForPane(paneID string) []domain.Record {
	if paneID == "" {
		return nil
	}
	var out []domain.Record
	for _, s := range a.ui.cache.services {
		if s.StringProp("paneId") == paneID && strings.EqualFold(s.StringProp("status"), "running") {
			out = append(out, s)
		}
	}
	return out
}

// focusItems constructs the Status Update list grouped hierarchically by
// Project -> Task -> items (summary_reports + always-visible running services + fallback dashboard items).
func (a *App) focusItems() []focusItem {
	filter := a.ui.focusFilter
	if filter == "" {
		filter = "all"
	}

	var items []focusItem
	var reportItems []focusItem

	for _, rep := range a.ui.cache.summaryReports {
		srcKind := rep.StringProp("sourceKind")
		srcID := rep.StringProp("sourceId")
		ignored := a.isSummaryIgnoredCached(srcKind, srcID)
		isRead := rep.BoolProp("read")
		switch filter {
		case "ignored":
			if !ignored {
				continue
			}
		case "unread":
			if ignored || isRead {
				continue
			}
		case "read":
			if ignored || !isRead {
				continue
			}
		case "services":
			continue
		default: // "all"
			if ignored {
				continue
			}
		}
		projID, projTitle := a.projectLabelForRecord(rep)
		tid := rep.StringProp("taskId")
		tTitle := cmp.Or(a.taskTitleByID(tid), "General")
		reportItems = append(reportItems, focusItem{
			section:      "STATUS UPDATES · " + projTitle,
			projectID:    projID,
			projectTitle: projTitle,
			taskID:       tid,
			taskTitle:    tTitle,
			record:       rep,
		})
	}

	// Sort summary reports by Project -> Task -> Unread first -> UpdatedAt desc
	slices.SortStableFunc(reportItems, func(x, y focusItem) int {
		xUnread, yUnread := 1, 1
		if !x.record.BoolProp("read") {
			xUnread = 0
		}
		if !y.record.BoolProp("read") {
			yUnread = 0
		}
		return cmp.Or(
			cmp.Compare(strings.ToLower(x.projectTitle), strings.ToLower(y.projectTitle)),
			cmp.Compare(strings.ToLower(x.taskTitle), strings.ToLower(y.taskTitle)),
			cmp.Compare(xUnread, yUnread),
			y.record.UpdatedAt.Compare(x.record.UpdatedAt),
			cmp.Compare(x.record.ID, y.record.ID),
		)
	})
	items = append(items, reportItems...)

	// Always show running services across panes (even if started many turns ago with no new summary!)
	if filter != "read" && filter != "ignored" {
		svcs := a.runningServices()
		for _, svc := range svcs {
			projID, projTitle := a.projectLabelForRecord(svc)
			tid := svc.StringProp("taskId")
			tTitle := cmp.Or(a.taskTitleByID(tid), a.paneTitleByID(svc.StringProp("paneId")), "Running Services")
			items = append(items, focusItem{
				section:      "RUNNING SERVICES",
				projectID:    projID,
				projectTitle: projTitle,
				taskID:       tid,
				taskTitle:    tTitle,
				isService:    true,
				record:       svc,
			})
		}
	}

	if filter == "services" || filter == "ignored" || filter == "read" || (filter == "unread" && len(items) > 0) {
		return items
	}

	// Standard Focus executive items (Questions, Recent Prompts, Recent Tasks, Live Panes, Artifacts)
	for _, q := range a.ui.cache.questions {
		if q.StringProp("status") == "open" && !a.isSummaryIgnoredCached("question", q.ID) {
			projID, projTitle := a.projectLabelForRecord(q)
			items = append(items, focusItem{
				section:      "NEEDS YOUR INPUT",
				projectID:    projID,
				projectTitle: projTitle,
				taskID:       q.StringProp("taskId"),
				taskTitle:    a.taskTitleByID(q.StringProp("taskId")),
				record:       q,
			})
		}
	}
	for i, tr := range a.ui.cache.turns {
		if i >= 4 {
			break
		}
		items = append(items, focusItem{section: "RECENT PROMPTS", record: tr})
	}
	for i, tk := range a.ui.cache.tasks {
		if i >= 4 {
			break
		}
		items = append(items, focusItem{section: "RECENT TASKS", record: tk})
	}
	panes := a.mux.List()
	for i := range panes {
		p := panes[i]
		rec := a.livePaneRecord(p)
		items = append(items, focusItem{section: "LIVE PANES", record: rec, pane: &p})
	}
	for _, d := range a.ui.cache.documents {
		items = append(items, focusItem{section: "ARTIFACTS & CONTEXT", record: d})
	}
	for _, pr := range a.ui.cache.prs {
		items = append(items, focusItem{section: "ARTIFACTS & CONTEXT", record: pr})
	}
	for _, sn := range a.ui.cache.snippets {
		items = append(items, focusItem{section: "ARTIFACTS & CONTEXT", record: sn})
	}
	for _, l := range a.ui.cache.links {
		items = append(items, focusItem{section: "ARTIFACTS & CONTEXT", record: l})
	}
	for _, sl := range a.ui.cache.slackMsgs {
		items = append(items, focusItem{section: "ARTIFACTS & CONTEXT", record: sl})
	}
	for _, v := range a.ui.cache.videos {
		items = append(items, focusItem{section: "ARTIFACTS & CONTEXT", record: v})
	}
	return items
}

func (a *App) cycleFocusFilter() string {
	modes := []string{"all", "unread", "read", "services", "ignored"}
	cur := cmp.Or(a.ui.focusFilter, "all")
	next := modes[0]
	for i, m := range modes {
		if m == cur {
			next = modes[(i+1)%len(modes)]
			break
		}
	}
	a.ui.focusFilter = next
	a.ui.focusIdx = 0
	return next
}

// drawFocusPage renders the hierarchical Status Update & Summary Report dashboard.
func (a *App) drawFocusPage(r render.Rect, pal render.Palette) {
	if r.W < 20 || r.H < 10 {
		return
	}
	padX := r.X + 4
	contentW := r.W - 8
	if contentW > 112 {
		padX = r.X + (r.W-112)/2
		contentW = 112
	}
	y := r.Y + 1

	unreadReps := 0
	for _, rep := range a.ui.cache.summaryReports {
		if !rep.BoolProp("read") && !a.isSummaryIgnoredCached(rep.StringProp("sourceKind"), rep.StringProp("sourceId")) {
			unreadReps++
		}
	}
	runSvcs := len(a.runningServices())
	todayCnt := len(a.todayTasksForDate(todayISO()))

	a.screen.DrawText(padX, y, contentW, greetingForNow()+" · Status Updates", pal.Text, pal.Bg, vt.AttrBold)
	y++
	sub := fmt.Sprintf("bright · %s · %d unread reports · %d running services · %d Today tasks · %d open Q",
		time.Now().Format("Monday, 2 January"), unreadReps, runSvcs, todayCnt, a.openAgentQuestionCount())
	a.screen.DrawText(padX, y, contentW, sub, pal.Muted, pal.Bg, vt.AttrItalic)
	y++

	// Filter strip
	curFilter := cmp.Or(a.ui.focusFilter, "all")
	fx := padX
	for _, f := range []struct {
		id, label string
	}{
		{"all", "All"},
		{"unread", fmt.Sprintf("Unread (%d)", unreadReps)},
		{"read", "Read"},
		{"services", fmt.Sprintf("Services (%d)", runSvcs)},
		{"ignored", "Don't Care"},
	} {
		fx = a.drawFilterChip(fx, y, padX+contentW, f.label, curFilter == f.id, pal)
	}
	a.screen.DrawTruncated(fx+1, y, max(0, padX+contentW-fx-1), "f filter · space preview · enter open · U read · D don't care · R refresh · g y Today · g s Sched", pal.Muted, pal.Bg, 0)
	y += 2

	items := a.focusItems()
	curIdx := clampIdx(a.ui.focusIdx, len(items))
	if len(items) == 0 {
		a.screen.DrawText(padX, y+1, contentW, "No items in this Focus filter. Press f to switch filter or R to refresh summary reports.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	focusAvail := max(1, (r.Y+r.H-4)-y)
	focusStart := a.computeVariableScrollWindow("focus_page", curIdx, len(items), focusAvail, func(i, st int) int {
		h := 1
		if i == st || items[i].section != items[i-1].section {
			h += 3
		}
		if items[i].record.Kind == "summary_report" && (i == st || items[i].taskTitle != items[i-1].taskTitle || items[i].section != items[i-1].section) {
			h++
		}
		return h
	})

	lastSection := ""
	lastTask := ""
	focusRendered := 0

	for i := focusStart; i < len(items); i++ {
		it := items[i]
		if y >= r.Y+r.H-4 {
			break
		}
		if it.section != lastSection {
			if lastSection != "" {
				y++
			}
			if y+2 >= r.Y+r.H-4 {
				break
			}
			hdrCol := pal.Blue
			switch {
			case it.section == "NEEDS YOUR INPUT":
				hdrCol = pal.Amber
			case it.section == "RUNNING SERVICES":
				hdrCol = pal.Emerald
			case strings.HasPrefix(it.section, "STATUS UPDATES"):
				hdrCol = pal.Cyan
			}
			a.screen.DrawText(padX, y, contentW, it.section, hdrCol, pal.Bg, vt.AttrBold)
			y++
			a.screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastSection = it.section
			lastTask = ""
		}

		// Task sub-header inside Project-grouped Status Updates
		if it.record.Kind == "summary_report" && it.taskTitle != lastTask && y+1 < r.Y+r.H-4 {
			a.screen.DrawTruncated(padX+1, y, contentW-2, "◆ Task: "+it.taskTitle, pal.Amber, pal.Bg, vt.AttrBold)
			y++
			lastTask = it.taskTitle
		}
		focusRendered++

		selected := !a.tasksModalOpen() && i == curIdx
		rowBG := pal.Bg
		if selected {
			rowBG = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, rowBG, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}

		rec := it.record
		starred := a.isRecordStarred(rec)
		nIcon, nCol, _ := a.nounStyle(rec.Kind, pal)
		rowX := a.drawStarGutter(padX, y, starred, rowBG, pal)
		rowW := max(12, contentW-starGutterWidth)

		switch {
		case rec.Kind == "summary_report":
			read := rec.BoolProp("read")
			dot := "●"
			dotCol := pal.Amber
			titleFG := pal.Text
			titleAttr := vt.AttrBold
			if read {
				dot = "○"
				dotCol = pal.Muted
				titleFG = pal.TextDim
				titleAttr = 0
			}
			titleFG, titleAttr = starredTextStyle(starred, titleFG, titleAttr, pal)
			rx := a.screen.DrawText(rowX, y, 2, dot, dotCol, rowBG, vt.AttrBold)
			rx = a.screen.DrawText(rx, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			// Build concise right-side meta: turn count, doc/link/service counts
			var badges []string
			if tc := rec.IntProp("turnCount"); tc > 0 {
				badges = append(badges, fmt.Sprintf("%dt", tc))
			}
			if dc := rec.IntProp("docCount"); dc > 0 {
				badges = append(badges, fmt.Sprintf("▤%d", dc))
			}
			if lc := rec.IntProp("linkCount"); lc > 0 {
				badges = append(badges, fmt.Sprintf("↗%d", lc))
			}
			svcCnt := rec.IntProp("serviceCount")
			if pid := rec.StringProp("paneId"); pid != "" {
				if liveCnt := len(a.runningServicesForPane(pid)); liveCnt > svcCnt {
					svcCnt = liveCnt
				}
			}
			if svcCnt > 0 {
				badges = append(badges, fmt.Sprintf("⚡%d svc", svcCnt))
			}
			meta := strings.Join(badges, " ")
			stateTag := "UNREAD"
			stateCol := pal.Amber
			if read {
				stateTag = "READ"
				stateCol = pal.Muted
			}
			rightReserve := len(meta) + len(stateTag) + 4
			a.screen.DrawTruncated(rx+1, y, max(12, padX+contentW-(rx+1)-rightReserve), rec.Title(), titleFG, rowBG, titleAttr)
			if meta != "" {
				a.screen.DrawText(padX+contentW-rightReserve+1, y, len(meta), meta, pal.Cyan, rowBG, 0)
			}
			a.screen.DrawText(padX+contentW-len(stateTag)-1, y, len(stateTag)+1, stateTag, stateCol, rowBG, vt.AttrBold)

		case rec.Kind == "service":
			a.screen.DrawText(rowX, y, 2, "⚡", pal.Emerald, rowBG, vt.AttrBold)
			paneLbl := cmp.Or(a.paneTitleByID(rec.StringProp("paneId")), rec.StringProp("paneId"), "service")
			a.screen.DrawTruncated(rowX+2, y, 20, paneLbl, pal.Cyan, rowBG, vt.AttrBold)
			url := cmp.Or(rec.StringProp("url"), rec.StringProp("command"), rec.Title())
			urlFG, urlAttr := starredTextStyle(starred, pal.Text, 0, pal)
			a.screen.DrawTruncated(rowX+23, y, max(12, rowW-47), url, urlFG, rowBG, urlAttr)
			a.screen.DrawText(padX+contentW-23, y, 23, "o open · x stop · X ask", pal.Emerald, rowBG, 0)

		case it.section == "NEEDS YOUR INPUT":
			a.screen.DrawText(rowX, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			lbl := cmp.Or(a.taskTitleByID(rec.StringProp("taskId")), rec.StringProp("paneId"))
			a.screen.DrawTruncated(rowX+2, y, 22, lbl, pal.Cyan, rowBG, vt.AttrBold)
			titleFG, titleAttr := starredTextStyle(starred, pal.Text, 0, pal)
			a.screen.DrawTruncated(rowX+25, y, max(10, rowW-44), rec.Title(), titleFG, rowBG, titleAttr)
			a.screen.DrawText(padX+contentW-18, y, 18, "enter group · a Q", pal.Amber, rowBG, vt.AttrBold)

		case it.section == "RECENT PROMPTS":
			st := rec.StringProp("status")
			a.screen.DrawText(rowX, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			anchor := cmp.Or(a.taskTitleByID(rec.StringProp("taskId")), a.paneTitleByID(rec.StringProp("paneId")), "Unassigned")
			a.screen.DrawTruncated(rowX+2, y, 24, anchor, pal.Accent, rowBG, vt.AttrBold)
			titleFG, titleAttr := starredTextStyle(starred, pal.Text, 0, pal)
			a.screen.DrawTruncated(rowX+27, y, max(10, rowW-41), rec.StringProp("prompt"), titleFG, rowBG, titleAttr)
			a.screen.DrawText(padX+contentW-12, y, 12, st, pal.SemanticColor(st), rowBG, vt.AttrBold)

		case it.section == "RECENT TASKS":
			st := rec.StringProp("status")
			fg := pal.Text
			var attr vt.Attr
			if st == "done" {
				fg = pal.Muted
			} else {
				fg, attr = starredTextStyle(starred, fg, attr, pal)
			}
			a.screen.DrawText(rowX, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(rowX+3, y, max(10, rowW-19), rec.Title(), fg, rowBG, attr)
			a.screen.DrawText(padX+contentW-14, y, 14, st, pal.SemanticColor(st), rowBG, 0)

		case it.section == "LIVE PANES":
			st := rec.StringProp("runStatus")
			a.screen.DrawText(rowX, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			titleFG, titleAttr := starredTextStyle(starred, pal.Text, vt.AttrBold, pal)
			a.screen.DrawTruncated(rowX+3, y, 24, rec.Title(), titleFG, rowBG, titleAttr)
			taskLbl := a.taskTitleByID(rec.StringProp("taskId"))
			if taskLbl != "" {
				tIcon, _, _ := a.nounStyle("task", pal)
				taskLbl = tIcon + " " + taskLbl
			} else {
				taskLbl = rec.StringProp("harness")
			}
			a.screen.DrawTruncated(rowX+29, y, max(8, rowW-45), taskLbl, pal.Muted, rowBG, 0)
			a.screen.DrawText(padX+contentW-14, y, 14, st, pal.SemanticColor(st), rowBG, vt.AttrBold)

		default:
			a.screen.DrawText(rowX, y, 2, nIcon, nCol, rowBG, vt.AttrBold)
			a.screen.DrawText(rowX+2, y, 12, rec.Kind, nCol, rowBG, vt.AttrBold)
			titleFG, titleAttr := starredTextStyle(starred, pal.Text, 0, pal)
			a.screen.DrawTruncated(rowX+15, y, max(10, rowW-36), rec.Title(), titleFG, rowBG, titleAttr)
			tLbl := a.taskTitleByID(rec.StringProp("taskId"))
			a.screen.DrawTruncated(padX+contentW-20, y, 20, tLbl, pal.Muted, rowBG, 0)
		}
		y++
	}
	a.drawScrollBadge(padX+contentW, r.Y+1, focusStart, focusRendered, len(items), pal, pal.Bg)

	if y+3 < r.Y+r.H {
		y++
		a.screen.DrawText(padX, y, contentW, "QUICK JUMP  (g1..g8 · g y Today · g Y Today modal · g s Schedules · g A About · g U Upgrade · ctrl+o back)", pal.Blue, pal.Bg, vt.AttrBold)
		y++
		qx := padX
		for _, p := range pageOrder {
			qx = a.screen.DrawText(qx, y, 4, "g"+p.num+" ", pal.Accent, pal.Bg, vt.AttrBold)
			qx = a.screen.DrawText(qx, y, 12, p.label+"  ", pal.TextDim, pal.Bg, 0)
		}
	}
}

// --- Deep-Link Navigation & Dedicated History Stack ---

func (a *App) currentNavEntry() navEntry {
	rec, _ := a.focusedRecord()
	idx := 0
	switch a.ui.page {
	case pageFocus:
		idx = a.ui.focusIdx
	case pageFeed:
		idx = a.ui.feedIdx
	case pageTasks:
		idx = a.ui.taskIdx
	case pageAgents:
		idx = a.ui.agentIdx
	case pageToday:
		idx = a.ui.todayIdx
	case pageSchedules:
		idx = a.ui.schedIdx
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
	case pageFocus:
		a.ui.focusIdx = e.idx
	case pageFeed:
		a.ui.feedIdx = e.idx
	case pageTasks:
		a.ui.taskIdx = e.idx
	case pageAgents:
		a.ui.agentIdx = e.idx
	case pageToday:
		a.ui.todayIdx = e.idx
	case pageSchedules:
		a.ui.schedIdx = e.idx
	case pageShow:
		if !e.showRef.IsZero() {
			a.ui.showRef = e.showRef
			a.ui.cache.showLoaded = false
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

// --- Summary Report Modal (`space` from Focus, `space`/`esc` closes) ---

func (a *App) openSummaryModal(rec domain.Record) {
	a.ui.overlay = overlaySummary
	a.ui.overlayInsert = false
	a.ui.summaryModalRef = rec.Ref()
	a.ui.summaryModalScroll = 0
	a.setStatus("Summary preview (space/esc close · enter deep-link · U toggle read · D don't care)", false)
}

func (a *App) closeSummaryModal() {
	a.ui.overlay = overlayNone
	a.ui.overlayInsert = false
	a.ui.summaryModalRef = domain.Ref{}
	a.ui.summaryModalScroll = 0
}

func (a *App) summaryModalRecord() (domain.Record, bool) {
	if a.ui.summaryModalRef.IsZero() {
		return a.focusedRecord()
	}
	if rec, ok := a.ui.cache.dotRecords[a.ui.summaryModalRef]; ok {
		return rec, true
	}
	if rec, err := a.store.Get(context.Background(), a.ui.summaryModalRef); err == nil {
		return rec, true
	}
	return a.focusedRecord()
}

func (a *App) drawSummaryModal(r render.Rect, pal render.Palette) {
	rec, ok := a.summaryModalRecord()
	if !ok {
		a.closeSummaryModal()
		return
	}
	box := a.cardModalBox(r)
	a.ui.overlayRect = box
	a.screen.DrawBox(box, pal.Focus, pal.Surface, true)
	for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
		a.screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
	}

	x := box.X + 2
	iw := max(12, box.W-4)
	maxX := box.X + box.W - 2
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	// Header
	hx := a.screen.DrawBadge(x, y, maxX, "◈ "+strings.ToUpper(rec.Kind), pal.Bg, pal.Cyan, true) + 1
	if rec.Kind == "summary_report" {
		if rec.BoolProp("read") {
			hx = a.screen.DrawBadge(hx, y, maxX, "READ · FROZEN", pal.Bg, pal.Muted, true) + 1
		} else {
			hx = a.screen.DrawBadge(hx, y, maxX, "UNREAD · LIVE", pal.Bg, pal.Amber, true) + 1
		}
	}
	a.screen.DrawTruncated(hx, y, max(8, maxX-hx), rec.Title(), pal.Text, pal.Surface, vt.AttrBold)
	y++
	a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	// Build body lines (structured low-cognitive-load Markdown or fallback summary)
	bodyText := strings.TrimSpace(rec.StringProp("body"))
	if bodyText == "" {
		bodyText = strings.TrimSpace(cmp.Or(rec.StringProp("summary"), rec.StringProp("outline"), rec.StringProp("prompt"), rec.Title()))
	}
	// Append live running services for this pane if not already in body
	if pid := rec.StringProp("paneId"); pid != "" {
		if svcs := a.runningServicesForPane(pid); len(svcs) > 0 && !strings.Contains(bodyText, "Running Services") {
			var sb strings.Builder
			sb.WriteString(bodyText + "\n\n## Running Services\n")
			for _, svc := range svcs {
				sb.WriteString(fmt.Sprintf("- %s: %s (x stop · X ask agent)\n", svc.Title(), cmp.Or(svc.StringProp("url"), svc.StringProp("command"))))
			}
			bodyText = sb.String()
		}
	}
	lines := wrapMultiline(bodyText, iw)

	dotsH := 2
	if a.ui.dots.HasFocus() {
		dotsH = 3
	}
	dotsY := footerY - dotsH
	bodyAvail := max(1, dotsY-y-1)
	maxScroll := max(0, len(lines)-bodyAvail)
	if a.ui.summaryModalScroll > maxScroll {
		a.ui.summaryModalScroll = maxScroll
	}
	for row := 0; row < bodyAvail && a.ui.summaryModalScroll+row < len(lines); row++ {
		ln := lines[a.ui.summaryModalScroll+row]
		fg := pal.Text
		var attr vt.Attr
		switch {
		case strings.HasPrefix(ln, "## ") || strings.HasPrefix(ln, "# "):
			fg = pal.Cyan
			attr = vt.AttrBold
		case strings.HasPrefix(ln, "- [UNREAD]"):
			fg = pal.Amber
			attr = vt.AttrBold
		case strings.HasPrefix(ln, "- [READ]"):
			fg = pal.Muted
		case strings.HasPrefix(ln, "- "):
			fg = pal.Text
		case strings.HasPrefix(ln, "  - "):
			fg = pal.TextDim
		}
		a.screen.DrawTruncated(x, y+row, iw, ln, fg, pal.Surface, attr)
	}
	a.drawScrollBadge(x+iw, y, a.ui.summaryModalScroll, min(bodyAvail, len(lines)-a.ui.summaryModalScroll), len(lines), pal, pal.Surface)

	if dotsY > y && dotsY < footerY {
		a.screen.DrawHLine(x, dotsY-1, iw, pal.Border, pal.Surface)
		a.screen.DrawTruncated(x, dotsY, iw, "LINKED ITEMS  (,/. step · enter open)", pal.Blue, pal.Surface, vt.AttrBold)
		a.drawRecordDotStrip(x, dotsY+1, iw, rec, true, pal.Surface, pal, "No linked items")
		if a.ui.dots.HasFocus() && dotsY+2 < footerY {
			a.drawDotDetail(x, dotsY+2, iw, pal.Surface, pal)
		}
	}

	footer := "enter deep-link · U toggle read · D don't care · j/k scroll · ,/. dots · space/esc close"
	if rec.Kind == "service" {
		footer = "o open URL · x stop service · X ask agent to stop · enter show · space/esc close"
	}
	a.screen.DrawTruncated(x, footerY, iw, footer, pal.Muted, pal.Surface, 0)
}

func (a *App) handleSummaryModalKey(k keymap.Key) {
	rec, ok := a.summaryModalRecord()
	if !ok {
		a.closeSummaryModal()
		return
	}
	switch k.Name {
	case "esc":
		if a.ui.dots.HasFocus() {
			a.ui.dots.ClearFocus()
			return
		}
		a.closeSummaryModal()
	case "space", "q":
		a.closeSummaryModal()
	case "j", "down":
		a.ui.summaryModalScroll++
	case "k", "up":
		if a.ui.summaryModalScroll > 0 {
			a.ui.summaryModalScroll--
		}
	case "ctrl+d", "pgdn":
		a.ui.summaryModalScroll += 8
	case "ctrl+u", "pgup":
		a.ui.summaryModalScroll = max(0, a.ui.summaryModalScroll-8)
	case ".":
		a.ui.dots.Step(1)
	case ",":
		a.ui.dots.Step(-1)
	case "U", "u":
		if rec.Kind == "summary_report" {
			a.runAction("summary.toggle_read", map[string]any{"id": rec.ID})
		} else if rec.Kind == "turn" {
			a.runAction("turn.toggle_read", map[string]any{"id": rec.ID})
		}
	case "D":
		if rec.Kind == "summary_report" {
			a.runAction("summary.dont_care", map[string]any{"id": rec.ID, "scope": "type"})
			a.closeSummaryModal()
		} else {
			a.runAction("summary.dont_care", map[string]any{"sourceKind": rec.Kind, "scope": "type"})
			a.closeSummaryModal()
		}
	case "o":
		if rec.Kind == "service" {
			a.runAction("service.open", map[string]any{"id": rec.ID})
		}
	case "x":
		if rec.Kind == "service" {
			a.runAction("service.stop", map[string]any{"id": rec.ID})
		} else if pid := rec.StringProp("paneId"); pid != "" {
			if svcs := a.runningServicesForPane(pid); len(svcs) > 0 {
				a.runAction("service.stop", map[string]any{"id": svcs[0].ID})
			}
		}
	case "X":
		if rec.Kind == "service" {
			a.runAction("service.ask_stop", map[string]any{"id": rec.ID})
		} else if pid := rec.StringProp("paneId"); pid != "" {
			if svcs := a.runningServicesForPane(pid); len(svcs) > 0 {
				a.runAction("service.ask_stop", map[string]any{"id": svcs[0].ID})
			}
		}
	case "enter":
		if a.ui.dots.HasFocus() {
			if dot, has := a.ui.dots.Focused(); has {
				a.closeSummaryModal()
				a.pushNavHistory()
				if err := a.openDotTarget(dot.Ref); err != nil {
					a.setStatus(err.Error(), true)
				}
				return
			}
		}
		a.closeSummaryModal()
		a.deepLinkRecord(rec)
	}
}
