package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/vt"
)

func todayISO() string {
	return time.Now().Local().Format("2006-01-02")
}

func taskDates(tk domain.Record) []string {
	seen := map[string]bool{}
	var out []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	add(tk.StringProp("todayDate"))
	switch raw := tk.Props["todayHistory"].(type) {
	case []string:
		for _, s := range raw {
			add(s)
		}
	case []any:
		for _, item := range raw {
			add(domain.FormatValue(item))
		}
	}
	return out
}

func taskOnDate(tk domain.Record, date string) bool {
	if date == "" {
		date = todayISO()
	}
	if tk.StringProp("todayDate") == date {
		return true
	}
	return slices.Contains(taskDates(tk), date)
}

// availableTodayDates returns all dates that have Today lists (sorted newest-first,
// always starting with today's date).
func (a *App) availableTodayDates() []string {
	today := todayISO()
	seen := map[string]bool{today: true}
	dates := []string{today}
	for _, tk := range a.ui.cache.tasks {
		for _, d := range taskDates(tk) {
			if !seen[d] {
				seen[d] = true
				dates = append(dates, d)
			}
		}
	}
	slices.SortFunc(dates, func(x, y string) int { return cmp.Compare(y, x) })
	return dates
}

func (a *App) activeTodayDate() string {
	if a.ui.todayDate == "" {
		return todayISO()
	}
	return a.ui.todayDate
}

func (a *App) stepTodayDate(delta int) {
	dates := a.availableTodayDates()
	if len(dates) == 0 {
		return
	}
	cur := a.activeTodayDate()
	idx := 0
	for i, d := range dates {
		if d == cur {
			idx = i
			break
		}
	}
	// Left (-1) moves to older date (higher index in newest-first), right (+1) moves toward today (lower index)
	next := clampIdx(idx-delta, len(dates))
	a.ui.todayDate = dates[next]
	a.ui.todayIdx = 0
	a.ui.todayModalIdx = 0
	a.setStatus("Today list -> "+a.ui.todayDate, false)
}

func (a *App) todayTasksForDate(date string) []domain.Record {
	if date == "" {
		date = todayISO()
	}
	var out []domain.Record
	for _, tk := range a.ui.cache.tasks {
		if taskOnDate(tk, date) {
			out = append(out, tk)
		}
	}
	return out
}

func (a *App) computeTodayProgressForTask(tk domain.Record) domain.TodayTaskProgress {
	var panes, turns, qs, svcs []domain.Record
	paneSet := map[string]bool{}
	for _, p := range a.ui.cache.savedPanes {
		if p.StringProp("taskId") == tk.ID {
			panes = append(panes, p)
			paneSet[p.ID] = true
		}
	}
	if a.mux != nil {
		for _, lp := range a.mux.List() {
			if lp.TaskID == tk.ID && !paneSet[lp.ID] {
				panes = append(panes, paneToRecord(lp))
				paneSet[lp.ID] = true
			}
		}
	}
	for _, tr := range a.ui.cache.turns {
		if tr.StringProp("taskId") == tk.ID || paneSet[tr.StringProp("paneId")] {
			turns = append(turns, tr)
		}
	}
	for _, q := range a.ui.cache.questions {
		if q.StringProp("taskId") == tk.ID || paneSet[q.StringProp("paneId")] {
			qs = append(qs, q)
		}
	}
	for _, s := range a.ui.cache.services {
		if s.StringProp("taskId") == tk.ID || paneSet[s.StringProp("paneId")] {
			svcs = append(svcs, s)
		}
	}
	return domain.BuildTodayTaskProgress(tk, panes, turns, qs, svcs)
}

// drawTodayPage renders the dedicated Today Mode page (`g y`) with date browsing across past days,
// task management, and concise per-task progress updates + linked detailed action checklists.
func (a *App) drawTodayPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 10 {
		return
	}
	date := a.activeTodayDate()
	isToday := date == todayISO()
	dates := a.availableTodayDates()

	// Top header strip
	a.screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	hx := r.X + 2
	tag := "☀ TODAY · " + date
	tagBG := pal.Amber
	if !isToday {
		tag = "◌ PAST DAY · " + date
		tagBG = pal.Cyan
	}
	hx = a.screen.DrawBadge(hx, r.Y, r.X+r.W-2, tag, pal.Bg, tagBG, true) + 2
	if len(dates) > 1 {
		hx = a.screen.DrawText(hx, r.Y, 24, fmt.Sprintf("‹ h/l %d day(s) ›", len(dates)), pal.TextDim, pal.Surface, 0) + 2
	}
	a.screen.DrawTruncated(hx, r.Y, max(0, r.X+r.W-hx-2), "a add task · t toggle today · R rollover · S sweep · enter checklist · g Y modal", pal.Muted, pal.Surface, 0)

	body := render.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 3}
	tasks := a.todayTasksForDate(date)
	cur := clampIdx(a.ui.todayIdx, len(tasks))

	leftW := max(28, body.W*42/100)
	rightX := body.X + leftW + 2
	rightW := max(20, body.W-leftW-2)

	// Left: Today Task List
	a.screen.DrawTruncated(body.X, body.Y, leftW, fmt.Sprintf("TODAY LIST (%d)", len(tasks)), pal.Amber, pal.Bg, vt.AttrBold)
	a.screen.DrawHLine(body.X, body.Y+1, leftW, pal.Border, pal.Bg)
	ly := body.Y + 2
	if len(tasks) == 0 {
		a.screen.DrawTruncated(body.X, ly+1, leftW, "No tasks on "+date+". Press a to add a task or h/l to browse past days.", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		titleW := max(8, leftW-18-starGutterWidth)
		for i, tk := range tasks {
			if ly >= body.Y+body.H {
				break
			}
			sel := i == cur && !a.tasksModalOpen()
			starred := tk.BoolProp("starred")
			bg := pal.Bg
			if sel {
				bg = pal.FocusBg
			}
			prog := a.computeTodayProgressForTask(tk)
			hGlyph, hCol := todayHealthGlyph(prog.Health, pal)
			titleFG, titleAttr := starredTextStyle(starred, pal.Text, vt.AttrBold, pal)
			lines := []string{tk.Title()}
			if sel {
				lines, _, _ = wrapEditableText(cmp.Or(tk.TaskBody(), tk.Title()), 0, titleW)
			}
			for li, ln := range lines {
				if ly >= body.Y+body.H {
					break
				}
				if sel {
					a.screen.FillRect(render.Rect{X: body.X, Y: ly, W: leftW, H: 1}, ' ', pal.Text, bg, 0)
					a.screen.SetCell(body.X, ly, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
				gx := a.drawStarGutter(body.X+1, ly, starred && li == 0, bg, pal)
				if li == 0 {
					a.screen.DrawText(gx, ly, 2, hGlyph, hCol, bg, vt.AttrBold)
					a.screen.DrawText(body.X+leftW-12, ly, 12, strings.ToUpper(prog.Health), hCol, bg, 0)
				}
				if sel {
					a.screen.DrawText(gx+2, ly, titleW, ln, titleFG, bg, titleAttr)
				} else {
					a.screen.DrawTruncated(gx+2, ly, titleW, ln, titleFG, bg, titleAttr)
				}
				ly++
			}
		}
	}

	// Vertical divider
	a.screen.DrawVLine(body.X+leftW+1, body.Y, body.H, pal.Border, pal.Bg)

	// Right: Short, Task-Specific Today Progress Update (Status + Blocked + What You Can Do + What Agents Can Do)
	if len(tasks) == 0 {
		return
	}
	selTask := tasks[cur]
	prog := a.computeTodayProgressForTask(selTask)
	ry := body.Y
	hdrLines, _, _ := wrapEditableText(cmp.Or(selTask.TaskBody(), selTask.Title()), 0, max(8, rightW-2))
	for hi, hl := range hdrLines {
		if ry >= body.Y+body.H-2 {
			break
		}
		if hi == 0 {
			a.screen.DrawText(rightX, ry, 2, "◆ ", pal.Text, pal.Bg, vt.AttrBold)
		}
		a.screen.DrawText(rightX+2, ry, max(8, rightW-2), hl, pal.Text, pal.Bg, vt.AttrBold)
		ry++
	}
	_, hCol := todayHealthGlyph(prog.Health, pal)
	a.screen.DrawBadge(rightX, ry, rightX+rightW, strings.ToUpper(prog.Health), pal.Bg, hCol, true)
	a.screen.DrawTruncated(rightX+len(prog.Health)+4, ry, max(8, rightW-len(prog.Health)-4), prog.StatusLine, pal.Text, pal.Bg, 0)
	ry += 2

	if len(prog.BlockedOn) > 0 && ry < body.Y+body.H-2 {
		a.screen.DrawText(rightX, ry, rightW, "BLOCKED / WAITING ON", pal.Rose, pal.Bg, vt.AttrBold)
		ry++
		for _, bl := range prog.BlockedOn {
			if ry >= body.Y+body.H-2 {
				break
			}
			a.screen.DrawTruncated(rightX+1, ry, rightW-1, "• "+bl, pal.Rose, pal.Bg, 0)
			ry++
		}
		ry++
	}

	if ry < body.Y+body.H-2 {
		a.screen.DrawTruncated(rightX, ry, rightW, "WHAT YOU CAN DO  (enter: open detailed checklist)", pal.Amber, pal.Bg, vt.AttrBold)
		ry++
		for _, act := range prog.UserActions {
			if ry >= body.Y+body.H-2 {
				break
			}
			a.screen.DrawTruncated(rightX+1, ry, rightW-1, "☐ "+act, pal.Text, pal.Bg, 0)
			ry++
		}
		ry++
	}

	if ry < body.Y+body.H-2 {
		a.screen.DrawText(rightX, ry, rightW, "WHAT AGENTS CAN DO", pal.Cyan, pal.Bg, vt.AttrBold)
		ry++
		if len(prog.AgentActions) == 0 {
			a.screen.DrawTruncated(rightX+1, ry, rightW-1, "• No agent panes assigned — press d to dispatch", pal.Muted, pal.Bg, vt.AttrItalic)
			ry++
		} else {
			for _, aa := range prog.AgentActions {
				if ry >= body.Y+body.H-2 {
					break
				}
				a.screen.DrawTruncated(rightX+1, ry, rightW-1, fmt.Sprintf("▸ %s: %s", aa.AgentName, aa.Summary), pal.TextDim, pal.Bg, 0)
				ry++
			}
		}
	}
}

func todayHealthGlyph(health string, pal render.Palette) (string, vt.Color) {
	switch health {
	case "done":
		return "✓", pal.Emerald
	case "good":
		return "●", pal.Emerald
	case "blocked":
		return "✗", pal.Rose
	case "needs_you":
		return "?", pal.Amber
	default:
		return "◐", pal.Cyan
	}
}

func (a *App) openTodayChecklistFor(tk domain.Record) {
	a.pushNavHistory()
	docID := cmp.Or(tk.StringProp("todayChecklistDocId"), "doc-today-"+tk.ID)
	// Ensure checklist doc exists in store
	if _, err := a.store.Get(a.ctxBG(), domain.Ref{Kind: "document", ID: docID}); err != nil {
		prog := a.computeTodayProgressForTask(tk)
		_, _ = a.store.Upsert(a.ctxBG(), "document", docID, map[string]any{
			"title":   "Today Checklist · " + tk.Title(),
			"format":  "md",
			"status":  prog.Health,
			"taskId":  tk.ID,
			"body":    prog.ChecklistMarkdown,
			"summary": prog.StatusLine,
		})
	}
	a.openRecordShow(domain.Ref{Kind: "document", ID: docID})
}

func (a *App) openAddTaskToTodayPicker() {
	var items []pickerItem
	today := todayISO()
	for _, tk := range a.ui.cache.tasks {
		badge := tk.StringProp("status")
		if tk.StringProp("todayDate") == today {
			badge = "☀ TODAY"
		}
		items = append(items, pickerItem{
			id:     tk.ID,
			label:  tk.Title(),
			detail: tk.ID + " · " + tk.StringProp("priority"),
			badge:  badge,
			color:  "amber",
		})
	}
	a.openPicker("Add Task to Today ("+today+")", "Pick a task to mark for Today", items, func(item pickerItem) {
		a.runAction("task.mark_today", map[string]any{"id": item.id})
	})
}

func (a *App) toggleTaskToday(tk domain.Record) {
	today := todayISO()
	if tk.StringProp("todayDate") == today {
		_, _ = a.store.SetProperty(a.ctxBG(), tk.Ref(), "todayDate", "")
		a.setStatus("Removed "+tk.Title()+" from Today", false)
		return
	}
	a.runAction("task.mark_today", map[string]any{"id": tk.ID})
}

func (a *App) handleTodayPageKey(k keymap.Key) bool {
	tasks := a.todayTasksForDate(a.activeTodayDate())
	switch k.Name {
	case "h", "left":
		a.stepTodayDate(-1)
		return true
	case "l", "right":
		a.stepTodayDate(1)
		return true
	case "a":
		a.openAddTaskToTodayPicker()
		return true
	case "S":
		a.runAction("today.sweep", nil)
		return true
	case "t":
		if len(tasks) > 0 {
			a.toggleTaskToday(tasks[clampIdx(a.ui.todayIdx, len(tasks))])
		}
		return true
	case "R":
		if len(tasks) > 0 {
			tk := tasks[clampIdx(a.ui.todayIdx, len(tasks))]
			a.runAction("task.rollover_today", map[string]any{"id": tk.ID})
		}
		return true
	case "enter", "c":
		if len(tasks) > 0 {
			a.openTodayChecklistFor(tasks[clampIdx(a.ui.todayIdx, len(tasks))])
		}
		return true
	}
	return false
}

// --- Today Modal (`g Y`) ---

func (a *App) openTodayModal() {
	a.ui.overlay = overlayToday
	a.ui.overlayInsert = false
	a.ui.todayModalIdx = 0
	a.setStatus("Today Modal (h/l browse past days · a add · t toggle · R rollover · S sweep · enter checklist · o full page)", false)
}

func (a *App) drawTodayModal(r render.Rect, pal render.Palette) {
	box := a.cardModalBox(r)
	a.ui.overlayRect = box
	a.screen.DrawBox(box, pal.Amber, pal.Surface, true)
	x := box.X + 2
	iw := max(12, box.W-4)
	maxX := box.X + box.W - 2
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	date := a.activeTodayDate()
	dates := a.availableTodayDates()
	lbl := "☀ TODAY · " + date
	if date != todayISO() {
		lbl = "◌ PAST DAY · " + date
	}
	hx := a.screen.DrawBadge(x, y, maxX, lbl, pal.Bg, pal.Amber, true) + 2
	a.screen.DrawTruncated(hx, y, max(8, maxX-hx), fmt.Sprintf("‹ h/l %d day(s) › · a add · R rollover · S sweep · o page", len(dates)), pal.Muted, pal.Surface, 0)
	y++
	a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	tasks := a.todayTasksForDate(date)
	cur := clampIdx(a.ui.todayModalIdx, len(tasks))
	if len(tasks) == 0 {
		a.screen.DrawTruncated(x, y+1, iw, "No tasks on "+date+". Press a to add a task to Today, or h/l to view past days.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		titleW := max(8, iw-36-starGutterWidth)
		for i, tk := range tasks {
			if y >= footerY-3 {
				break
			}
			bg := pal.Surface
			sel := i == cur
			starred := tk.BoolProp("starred")
			if sel {
				bg = pal.FocusBg
			}
			prog := a.computeTodayProgressForTask(tk)
			g, col := todayHealthGlyph(prog.Health, pal)
			titleFG, titleAttr := starredTextStyle(starred, pal.Text, vt.AttrBold, pal)
			lines := []string{tk.Title()}
			if sel {
				lines, _, _ = wrapEditableText(cmp.Or(tk.TaskBody(), tk.Title()), 0, titleW)
			}
			for li, ln := range lines {
				if y >= footerY-3 {
					break
				}
				if sel {
					a.screen.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 1, H: 1}, ' ', pal.Text, bg, 0)
					a.screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
				gx := a.drawStarGutter(x, y, starred && li == 0, bg, pal)
				if li == 0 {
					a.screen.DrawText(gx, y, 2, g, col, bg, vt.AttrBold)
					a.screen.DrawTruncated(x+max(10, iw-33), y, 33, prog.StatusLine, col, bg, 0)
				}
				if sel {
					a.screen.DrawText(gx+2, y, titleW, ln, titleFG, bg, titleAttr)
				} else {
					a.screen.DrawTruncated(gx+2, y, titleW, ln, titleFG, bg, titleAttr)
				}
				y++
			}
		}
		// Compact preview of selected task's checklist actions
		sel := tasks[cur]
		prog := a.computeTodayProgressForTask(sel)
		if y+2 < footerY {
			y++
			a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
			y++
			a.screen.DrawTruncated(x, y, iw, "Next for you: "+cmp.Or(firstOrEmpty(prog.UserActions), "All clear")+"  (enter: detailed checklist)", pal.Amber, pal.Surface, 0)
		}
	}
	a.screen.DrawTruncated(x, footerY, iw, "j/k move · h/l past days · a add · t toggle · R rollover · S sweep · enter checklist · o full page · esc close", pal.Muted, pal.Surface, 0)
}

func firstOrEmpty(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func (a *App) handleTodayModalKey(k keymap.Key) {
	tasks := a.todayTasksForDate(a.activeTodayDate())
	switch k.Name {
	case "esc", "q", "space":
		a.ui.overlay = overlayNone
	case "j", "down":
		a.ui.todayModalIdx = clampIdx(a.ui.todayModalIdx+1, len(tasks))
	case "k", "up":
		a.ui.todayModalIdx = clampIdx(a.ui.todayModalIdx-1, len(tasks))
	case "h", "left":
		a.stepTodayDate(-1)
	case "l", "right":
		a.stepTodayDate(1)
	case "a":
		a.ui.overlay = overlayNone
		a.openAddTaskToTodayPicker()
	case "t":
		if len(tasks) > 0 {
			a.toggleTaskToday(tasks[clampIdx(a.ui.todayModalIdx, len(tasks))])
		}
	case "R":
		if len(tasks) > 0 {
			a.runAction("task.rollover_today", map[string]any{"id": tasks[clampIdx(a.ui.todayModalIdx, len(tasks))].ID})
		}
	case "S":
		a.runAction("today.sweep", nil)
	case "o":
		a.ui.overlay = overlayNone
		a.pushNavHistory()
		a.ui.page = pageToday
	case "enter":
		if len(tasks) > 0 {
			a.ui.overlay = overlayNone
			a.openTodayChecklistFor(tasks[clampIdx(a.ui.todayModalIdx, len(tasks))])
		}
	}
}

// --- Schedules & Background Activity Monitor Page (`g s`) ---

func (a *App) scheduleMonitorRows() []domain.Record {
	var rows []domain.Record
	rows = append(rows, a.ui.cache.schedules...)
	rows = append(rows, a.runningServices()...)
	for _, r := range a.ui.cache.runs {
		if st := r.StringProp("status"); st == "running" || st == "needs_input" {
			rows = append(rows, r)
		}
	}
	for _, p := range a.ui.cache.pomodoros {
		if st := p.StringProp("state"); st == "focus" || st == "break" || st == "paused" {
			rows = append(rows, p)
		}
	}
	return rows
}

func (a *App) drawSchedulesPage(r render.Rect, pal render.Palette) {
	if r.W < 24 || r.H < 10 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	enabledScheds := 0
	for _, sc := range a.ui.cache.schedules {
		if sc.BoolProp("enabled") {
			enabledScheds++
		}
	}
	livePanes := 0
	if a.mux != nil {
		for _, p := range a.mux.List() {
			if p.Alive {
				livePanes++
			}
		}
	}

	a.screen.DrawText(padX, y, contentW, "Schedules & Background Monitor", pal.Text, pal.Bg, vt.AttrBold)
	y++
	a.screen.DrawTruncated(padX, y, contentW,
		fmt.Sprintf("%d/%d schedules active · %d running services · %d live panes · space toggle · r run now · n new · x stop svc · enter edit",
			enabledScheds, len(a.ui.cache.schedules), len(a.runningServices()), livePanes),
		pal.Muted, pal.Bg, 0)
	y += 2

	rows := a.scheduleMonitorRows()
	if len(rows) == 0 {
		a.screen.DrawText(padX, y+1, contentW, "No schedules or background jobs running. Press n to create a schedule.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	cur := clampIdx(a.ui.schedIdx, len(rows))
	lastKind := ""
	for i, rec := range rows {
		if y >= r.Y+r.H-2 {
			break
		}
		if rec.Kind != lastKind {
			if lastKind != "" {
				y++
			}
			secTitle := strings.ToUpper(rec.Kind) + "S"
			secCol := pal.Blue
			switch rec.Kind {
			case "schedule":
				secTitle = "CONFIGURED SCHEDULES"
				secCol = pal.Cyan
			case "service":
				secTitle = "RUNNING BACKGROUND SERVICES"
				secCol = pal.Emerald
			case "run":
				secTitle = "ACTIVE PIPELINE RUNS"
				secCol = pal.Amber
			case "pomodoro":
				secTitle = "ACTIVE TIMERS"
				secCol = pal.Violet
			}
			a.screen.DrawText(padX, y, contentW, secTitle, secCol, pal.Bg, vt.AttrBold)
			y++
			a.screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastKind = rec.Kind
		}
		sel := i == cur && !a.tasksModalOpen()
		bg := pal.Bg
		if sel {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := a.isRecordStarred(rec)
		gx := a.drawStarGutter(padX, y, starred, bg, pal)
		icon, col, _ := a.nounStyle(rec.Kind, pal)
		a.screen.DrawText(gx, y, 2, icon, col, bg, vt.AttrBold)
		titleFG, titleAttr := starredTextStyle(starred, pal.Text, vt.AttrBold, pal)
		a.screen.DrawTruncated(gx+2, y, 28, rec.Title(), titleFG, bg, titleAttr)

		var detail string
		switch rec.Kind {
		case "schedule":
			en := "OFF"
			if rec.BoolProp("enabled") {
				en = "ON"
			}
			detail = fmt.Sprintf("[%s] every %ds · %s · runs=%d · last=%s",
				en, rec.IntProp("everySeconds"), rec.StringProp("action"), rec.IntProp("runCount"), cmp.Or(rec.StringProp("lastStatus"), "idle"))
		case "service":
			detail = fmt.Sprintf("[%s] %s · pane=%s · o open · x stop · X ask",
				strings.ToUpper(rec.StringProp("status")), cmp.Or(rec.StringProp("url"), rec.StringProp("command")), a.paneTitleByID(rec.StringProp("paneId")))
		case "run":
			detail = fmt.Sprintf("[%s] step=%s · %s", rec.StringProp("status"), rec.StringProp("currentStep"), rec.StringProp("summary"))
		case "pomodoro":
			rem := rec.IntProp("remainingSec")
			detail = fmt.Sprintf("[%s] %02d:%02d remaining", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60)
		}
		a.screen.DrawTruncated(padX+33, y, max(10, contentW-34), detail, pal.TextDim, bg, 0)
		y++
	}
}
