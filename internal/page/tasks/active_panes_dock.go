package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const dockMaxVisibleRows = 6

// activePaneRow is a pure display DTO for one live pane line in the Tasks Active Panes dock.
// Kept methodless so strict encapsulation treats it as data, not stateful behavior.
type activePaneRow struct {
	pane          domain.Record
	name          string
	status        string
	taskID        string
	summary       string
	isEmpty       bool
	since         time.Time
	hasSince      bool
	promptTime    time.Time
	hasPromptTime bool
	sortTime      time.Time
	isShell       bool
}

func activePanesDockEnabled(s page.Snapshot) bool {
	return s != nil && s.Flag("ui.tasks_active_panes_dock", true)
}

func dockStableActiveSortEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag("ui.tasks_dock_stable_active_sort", true)
}

func compareDockName(a, b activePaneRow) int {
	if c := strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.name, b.name); c != 0 {
		return c
	}
	return cmp.Compare(a.pane.ID, b.pane.ID)
}

func (p *Page) dockFocused(s page.Snapshot) bool {
	return !p.modal && p.dockFocus && p.activePanesDockVisible(s)
}

func (p *Page) activePanesDockVisible(s page.Snapshot) bool {
	if p.modal || !activePanesDockEnabled(s) {
		return false
	}
	return len(p.activePaneRows(s)) > 0
}

func dockStatusPriority(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "needs_input":
		return 0
	case "running", "working", "in_progress":
		return 1
	default:
		return 2
	}
}

func dockPaneRecordForScope(wp page.Pane) domain.Record {
	if wp.Task == "" || wp.Record.StringProp("taskId") != "" {
		return wp.Record
	}
	cp := wp.Record.Clone()
	if cp.Props == nil {
		cp.Props = map[string]any{}
	}
	cp.Props["taskId"] = wp.Task
	return cp
}

func collapseSingleLine(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	return strings.Join(strings.Fields(text), " ")
}

func dockPromptSummary(pane domain.Record, latestTurn domain.Record, hasTurn bool, sumRec domain.Record, hasSum bool, s page.Snapshot) (string, bool) {
	if hasTurn {
		if prompt := collapseSingleLine(latestTurn.StringProp("prompt")); prompt != "" {
			return prompt, false
		}
		if title := collapseSingleLine(latestTurn.StringProp("title")); title != "" {
			return title, false
		}
	}
	if hasSum {
		for _, prop := range []string{"headline", "summary", "outline"} {
			if txt := collapseSingleLine(sumRec.StringProp(prop)); txt != "" {
				return txt, false
			}
		}
	}
	if lines := s.RecentLines(pane.ID, 3); len(lines) > 0 {
		for i := len(lines) - 1; i >= 0; i-- {
			if ln := collapseSingleLine(lines[i]); ln != "" {
				return ln, false
			}
		}
	}
	if cmd := collapseSingleLine(pane.StringProp("command")); cmd != "" {
		return cmd, false
	}
	return "(awaiting prompt…)", true
}

func dockElapsedStart(pane domain.Record, latestPromptTurn domain.Record, hasPromptTurn bool) (time.Time, bool) {
	if hasPromptTurn && !latestPromptTurn.CreatedAt.IsZero() {
		return latestPromptTurn.CreatedAt, true
	}
	if !pane.CreatedAt.IsZero() {
		return pane.CreatedAt, true
	}
	return time.Time{}, false
}

func formatDockDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSec := int(d.Seconds())
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	totalMin := totalSec / 60
	if totalMin < 60 {
		return fmt.Sprintf("%dm", totalMin)
	}
	totalHr := totalMin / 60
	remMin := totalMin % 60
	if totalHr < 24 {
		return fmt.Sprintf("%dh%02dm", totalHr, remMin)
	}
	days := totalHr / 24
	remHr := totalHr % 24
	return fmt.Sprintf("%dd%dh", days, remHr)
}

func (p *Page) activePaneRows(s page.Snapshot) []activePaneRow {
	if s == nil {
		return nil
	}
	p.index.of(s)
	ws := s.Workspace("")
	if len(ws) == 0 {
		return nil
	}
	rows := make([]activePaneRow, 0, len(ws))
	for _, wp := range ws {
		rec := wp.Record
		if !rec.BoolProp("alive") {
			continue
		}
		if !page.ScopeMatches(s, dockPaneRecordForScope(wp)) {
			continue
		}
		status := cmp.Or(strings.TrimSpace(rec.StringProp("runStatus")), "idle")
		latestTurn, hasTurn := p.index.latestTurn(rec.ID)
		latestPromptTurn, hasPromptTurn := p.index.latestPromptTurn(rec.ID)
		summaryTurn, hasSummaryTurn := latestTurn, hasTurn
		if hasPromptTurn {
			summaryTurn, hasSummaryTurn = latestPromptTurn, true
		}
		var sumRec domain.Record
		var hasSum bool
		if hasSummaryTurn {
			sumRec, hasSum = p.index.summaryFor(summaryTurn, 1)
		} else {
			sumRec, hasSum = p.index.summaryForPane(rec.ID)
		}
		taskID := cmp.Or(strings.TrimSpace(wp.Task), strings.TrimSpace(rec.StringProp("taskId")), p.index.taskForPane(rec.ID))
		if taskID == "" && hasPromptTurn {
			taskID = strings.TrimSpace(latestPromptTurn.StringProp("taskId"))
		}
		if taskID == "" && hasTurn {
			taskID = strings.TrimSpace(latestTurn.StringProp("taskId"))
		}
		summary, isEmpty := dockPromptSummary(rec, summaryTurn, hasSummaryTurn, sumRec, hasSum, s)
		since, hasSince := dockElapsedStart(rec, latestPromptTurn, hasPromptTurn)
		promptTime := time.Time{}
		hasPromptTime := hasPromptTurn && !latestPromptTurn.CreatedAt.IsZero()
		if hasPromptTime {
			promptTime = latestPromptTurn.CreatedAt
		}
		sortTime := cmp.Or(rec.UpdatedAt, rec.CreatedAt)
		if hasTurn {
			tTime := cmp.Or(latestTurn.UpdatedAt, latestTurn.CreatedAt)
			if tTime.After(sortTime) {
				sortTime = tTime
			}
		}
		name := cmp.Or(strings.TrimSpace(rec.StringProp("title")), rec.ID)
		rows = append(rows, activePaneRow{
			pane:          rec,
			name:          name,
			status:        status,
			taskID:        taskID,
			summary:       summary,
			isEmpty:       isEmpty,
			since:         since,
			hasSince:      hasSince,
			promptTime:    promptTime,
			hasPromptTime: hasPromptTime,
			sortTime:      sortTime,
			isShell:       strings.EqualFold(strings.TrimSpace(rec.StringProp("harness")), "shell"),
		})
	}
	if dockStableActiveSortEnabled(s) {
		slices.SortFunc(rows, func(a, b activePaneRow) int {
			pa, pb := dockStatusPriority(a.status), dockStatusPriority(b.status)
			if c := cmp.Compare(pa, pb); c != 0 {
				return c
			}
			if pa < 2 {
				return compareDockName(a, b)
			}
			if a.hasPromptTime != b.hasPromptTime {
				if a.hasPromptTime {
					return -1
				}
				return 1
			}
			if a.hasPromptTime {
				if c := b.promptTime.Compare(a.promptTime); c != 0 {
					return c
				}
			}
			return compareDockName(a, b)
		})
	} else {
		slices.SortFunc(rows, func(a, b activePaneRow) int {
			if c := cmp.Compare(dockStatusPriority(a.status), dockStatusPriority(b.status)); c != 0 {
				return c
			}
			if c := b.sortTime.Compare(a.sortTime); c != 0 {
				return c
			}
			return cmp.Compare(a.pane.ID, b.pane.ID)
		})
	}
	return rows
}

// activePanesDockHeight returns how many terminal rows the dock uses out of bodyAvail (h - 1).
func (p *Page) activePanesDockHeight(bodyAvail int, s page.Snapshot) int {
	if p.modal || bodyAvail < 7 || !activePanesDockEnabled(s) {
		return 0
	}
	rows := p.activePaneRows(s)
	if len(rows) == 0 {
		return 0
	}
	if p.dockCollapsed || bodyAvail < 9 {
		return 1
	}
	maxRows := min(dockMaxVisibleRows, max(1, (bodyAvail-4)/3))
	return 1 + min(len(rows), maxRows)
}

func (p *Page) settleDock(bodyAvail int, s page.Snapshot) {
	rows := p.activePaneRows(s)
	if len(rows) == 0 || !activePanesDockEnabled(s) || bodyAvail < 7 {
		p.dockFocus = false
		p.dockIdx = 0
		p.dockScroll = 0
		return
	}
	p.dockIdx = clamp(p.dockIdx, len(rows))
	visRows := max(1, p.activePanesDockHeight(bodyAvail, s)-1)
	if p.dockIdx < p.dockScroll {
		p.dockScroll = p.dockIdx
	} else if p.dockIdx >= p.dockScroll+visRows {
		p.dockScroll = p.dockIdx - visRows + 1
	}
	maxScroll := max(0, len(rows)-visRows)
	p.dockScroll = clamp(p.dockScroll, maxScroll+1)
}

func (p *Page) stepDockVertical(step int, s page.Snapshot) []page.Effect {
	if p.modal || step == 0 {
		return nil
	}
	if step > 0 {
		if !activePanesDockEnabled(s) {
			return []page.Effect{page.Status{Text: "Active Panes dock is hidden (g h d to show)"}}
		}
		rows := p.activePaneRows(s)
		if len(rows) == 0 {
			return []page.Effect{page.Status{Text: "No active panes running"}}
		}
		if !p.dockFocus {
			p.dockPrevHub = p.hubFocus
			p.dockFocus = true
			p.paneFilterFocus = false
			p.dockIdx = clamp(p.dockIdx, len(rows))
		}
		if p.dockCollapsed {
			return []page.Effect{page.Status{Text: "Active Panes dock (collapsed) · enter/z expand · ctrl+w k leave"}}
		}
		return []page.Effect{page.Status{Text: "Active Panes dock · enter task+thread · v live pane · z collapse · ctrl+w k leave"}}
	}
	// step < 0 (ctrl+w k / up): leave dock back to previous upper region
	if !p.dockFocus {
		return nil
	}
	p.dockFocus = false
	p.hubFocus = p.dockPrevHub && p.canSplit(s)
	if p.hubFocus {
		return []page.Effect{page.Status{Text: "Task Hub"}}
	}
	return []page.Effect{page.Status{Text: "Tasks tree"}}
}

func (p *Page) dockToggleCollapse(s page.Snapshot) []page.Effect {
	p.dockCollapsed = !p.dockCollapsed
	if p.dockCollapsed {
		return []page.Effect{page.Status{Text: "Collapsed Active Panes dock (enter/z expand)"}}
	}
	return []page.Effect{page.Status{Text: "Expanded Active Panes dock"}}
}

func (p *Page) dockOpenLive(s page.Snapshot) []page.Effect {
	rows := p.activePaneRows(s)
	if len(rows) == 0 {
		return nil
	}
	row := rows[clamp(p.dockIdx, len(rows))]
	p.dockFocus = false
	return []page.Effect{page.Attach{Pane: row.pane.ID, OnAgents: true}}
}

func (p *Page) dockActivate(s page.Snapshot) []page.Effect {
	if p.dockCollapsed {
		p.dockCollapsed = false
		return []page.Effect{page.Status{Text: "Expanded Active Panes dock"}}
	}
	rows := p.activePaneRows(s)
	if len(rows) == 0 {
		return nil
	}
	row := rows[clamp(p.dockIdx, len(rows))]
	return p.dockJumpToTaskAndThread(row, s)
}

func (p *Page) dockJumpToTaskAndThread(row activePaneRow, s page.Snapshot) []page.Effect {
	p.dockFocus = false
	taskID := row.taskID
	if taskID == "" {
		return []page.Effect{page.Attach{Pane: row.pane.ID, OnAgents: true}}
	}
	all := allTasks(s)
	hasTask := slices.ContainsFunc(all, func(t domain.Record) bool { return t.ID == taskID })
	if !hasTask {
		return []page.Effect{page.Attach{Pane: row.pane.ID, OnAgents: true}}
	}
	if !slices.ContainsFunc(p.visible(s), func(t domain.Record) bool { return t.ID == taskID }) {
		p.todayOnly = false
		p.view = 0
		p.expandAncestors(taskID, all)
	}
	p.b.selectByID(p.visible(s), taskID)

	tk, hasTK := p.hubTask(s)
	taskLabel := cmp.Or(s.TaskTitle(taskID), taskID)
	if hasTK && tk.ID == taskID {
		taskLabel = cmp.Or(tk.Title(), taskLabel)
	}
	if hasTK {
		p.openDrawer(s)
	}
	if !p.canSplit(s) || !hasTK {
		p.hubFocus = false
		return []page.Effect{page.Status{Text: fmt.Sprintf("Focused task %s (open split g H for thread, or ctrl+w j -> v for live pane)", taskLabel)}}
	}

	p.hubFocus = true
	p.paneFilterFocus = false
	groups := p.index.of(s)[tk.ID]
	hasPaneTurn := slices.ContainsFunc(groups[threadTab-1], func(tr domain.Record) bool {
		return strings.TrimSpace(tr.StringProp("paneId")) == row.pane.ID
	})
	if hasPaneTurn {
		p.hubTab = threadTab
		if allowed := p.threadPanes[tk.ID]; len(allowed) > 0 && !slices.Contains(allowed, row.pane.ID) {
			delete(p.threadPanes, tk.ID)
		}
		if p.paneTurnIdx == nil {
			p.paneTurnIdx = map[string]int{}
		}
		p.paneTurnIdx[row.pane.ID] = 0
		match, found := p.findPaneTurnInHub(tk, row.pane.ID, s)
		if !found && strings.TrimSpace(p.hubSearchText()) != "" {
			p.searchHub(page.Search{Op: "clear"}, s)
			match, found = p.findPaneTurnInHub(tk, row.pane.ID, s)
		}
		if found {
			p.turnToRow(tk, match, s)
			rows := p.hubRows(tk, s)
			if idx := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Ref() == match.Ref() }); idx >= 0 {
				p.focusHubRow(idx)
				p.followHubRow(rows, s)
			} else if idx := slices.IndexFunc(rows, func(r domain.Record) bool { return strings.TrimSpace(r.StringProp("paneId")) == row.pane.ID }); idx >= 0 {
				p.focusHubRow(idx)
				p.followHubRow(rows, s)
			}
		} else {
			p.focusHubRow(0)
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Jumped to %s · Thread (%s)", taskLabel, row.name)}}
	}

	// Pane has a task but no recorded turns yet -> focus its live row on the Panes tab.
	p.hubTab = 2
	rows := p.hubRows(tk, s)
	if idx := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Kind == "pane" && r.ID == row.pane.ID }); idx >= 0 {
		p.focusHubRow(idx)
		p.followHubRow(rows, s)
	} else {
		p.focusHubRow(0)
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Jumped to %s · Panes (%s)", taskLabel, row.name)}}
}

func (p *Page) findPaneTurnInHub(tk domain.Record, paneID string, s page.Snapshot) (domain.Record, bool) {
	groups := p.index.of(s)[tk.ID]
	if threadCardsEnabled(s) {
		turns := groups[threadTab-1]
		kept := slices.DeleteFunc(slices.Clone(turns), func(rec domain.Record) bool { return !p.passes(tk.ID, rec) })
		var replyAnchor domain.Ref
		if rep, open := s.Replying(); open {
			replyAnchor = rep
		}
		cards := groupThreadCards(kept, &p.index, p.paneTurnIdx, replyAnchor)
		matcher := p.hubSearchMatcher(s, "turn")
		for _, c := range cards {
			if c.paneID == paneID && threadCardMatches(c, matcher, s) {
				return c.rep, true
			}
		}
		return domain.Record{}, false
	}
	var latest domain.Record
	for _, tr := range groups[threadTab-1] {
		if strings.TrimSpace(tr.StringProp("paneId")) == paneID && p.passes(tk.ID, tr) {
			latest = tr
		}
	}
	return latest, latest.ID != ""
}

func (p *Page) drawActivePanesDock(c page.Canvas, r render.Rect, s page.Snapshot) {
	if r.H <= 0 || r.W < 12 {
		return
	}
	rows := p.activePaneRows(s)
	if len(rows) == 0 {
		return
	}
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "dock",
	})
	pal := c.Palette
	focused := p.dockFocused(s) && c.Live
	hdrBG := pal.Surface
	if focused && p.dockCollapsed {
		hdrBG = pal.FocusBg
	}
	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, hdrBG, 0)

	runningCnt, needsCnt := 0, 0
	for _, row := range rows {
		switch strings.ToLower(row.status) {
		case "running", "working", "in_progress":
			runningCnt++
		case "needs_input":
			needsCnt++
		}
	}

	hx := r.X + 1
	maxX := r.X + r.W - 1
	if focused && p.dockCollapsed {
		c.Screen.DrawText(r.X, r.Y, 1, "▌", pal.Focus, hdrBG, vt.AttrBold)
	}
	chev := "▾"
	if p.dockCollapsed {
		chev = "▸"
	}
	chevCol := pal.Cyan
	if focused {
		chevCol = pal.Focus
	}
	hx = c.Screen.DrawText(hx, r.Y, max(0, maxX-hx), chev+" Active Panes ", chevCol, hdrBG, vt.AttrBold)
	hx = c.Screen.DrawText(hx, r.Y, max(0, maxX-hx), fmt.Sprintf("(%d)", len(rows)), pal.Text, hdrBG, vt.AttrBold)
	if needsCnt > 0 && hx+4 < maxX {
		hx = c.Screen.DrawText(hx, r.Y, max(0, maxX-hx), fmt.Sprintf(" · %d needs input", needsCnt), pal.Orange, hdrBG, vt.AttrBold)
	}
	if runningCnt > 0 && hx+4 < maxX {
		hx = c.Screen.DrawText(hx, r.Y, max(0, maxX-hx), fmt.Sprintf(" · %d running", runningCnt), pal.Amber, hdrBG, vt.AttrBold)
	}

	hint := "ctrl+w j focus · g h d hide"
	if focused {
		if p.dockCollapsed {
			hint = "enter/z expand · ctrl+w k leave"
		} else {
			hint = "enter task+thread · v live · z collapse · ctrl+w k leave"
		}
	}
	visRows := max(0, r.H-1)
	if !p.dockCollapsed && visRows > 0 && len(rows) > visRows {
		start := clamp(p.dockScroll, max(1, len(rows)-visRows+1))
		end := min(len(rows), start+visRows)
		hint = fmt.Sprintf("%d-%d/%d · %s", start+1, end, len(rows), hint)
	}
	hintW := runewidth.StringWidth(hint)
	if hx+2+hintW <= maxX {
		c.Screen.DrawText(maxX-hintW, r.Y, hintW, hint, pal.Muted, hdrBG, 0)
	} else if hx+4 < maxX {
		c.Screen.DrawTruncated(hx+2, r.Y, maxX-(hx+2), hint, pal.Muted, hdrBG, 0)
	}

	if p.dockCollapsed || visRows == 0 {
		return
	}

	curIdx := clamp(p.dockIdx, len(rows))
	start := clamp(p.dockScroll, max(1, len(rows)-visRows+1))
	if curIdx < start {
		start = curIdx
	} else if curIdx >= start+visRows {
		start = curIdx - visRows + 1
	}

	// Compute crisp aligned pane-name column width bounded so prompt summary always dominates.
	maxNameW := 0
	for _, row := range rows[start:min(len(rows), start+visRows)] {
		if nw := runewidth.StringWidth(domain.WaitingMark(row.pane) + row.name); nw > maxNameW {
			maxNameW = nw
		}
	}
	nameCap := max(10, min(26, r.W/3))
	nameColW := min(max(10, maxNameW), nameCap)
	now := s.Now()

	for i := 0; i < visRows; i++ {
		idx := start + i
		if idx >= len(rows) {
			break
		}
		row := rows[idx]
		y := r.Y + 1 + i
		isCur := focused && idx == curIdx
		bg := pal.Bg
		if isCur {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: "page",
			Kind:  "dock_row",
			ID:    row.pane.ID,
			Index: idx,
		})

		if isCur {
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, vt.AttrBold)
		}

		// 1) Status indicator glyph (semantic unique color, recorded for g ? Indicators Help).
		spec, _ := domain.LookupStatusIndicator(row.status)
		glyph := cmp.Or(spec.Glyph, "●")
		statusCol := pal.SemanticColor(row.status)
		gx := r.X + 2
		c.Screen.DrawText(gx, y, 2, glyph, statusCol, bg, vt.AttrBold)
		if spec.Key != "" {
			c.Screen.RecordIndicator(render.RenderedIndicator{
				Key:        spec.Key,
				Label:      spec.Label,
				Glyph:      glyph,
				ColorToken: spec.ColorToken,
				Category:   spec.Category,
				Meaning:    spec.Meaning,
				BadgeRect:  render.Rect{X: gx, Y: y, W: 1, H: 1},
				OwnerRect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
				OwnerRef:   row.pane.Ref(),
				OwnerLabel: row.name,
			})
		}

		// 2) Elapsed / running duration (right-aligned, Style 3).
		durStr := ""
		durCol := pal.Muted
		var durAttr vt.Attr
		if row.hasSince {
			durStr = formatDockDuration(now.Sub(row.since))
			switch strings.ToLower(row.status) {
			case "running", "working", "in_progress":
				durCol = pal.Amber
				durAttr = vt.AttrBold
			case "needs_input":
				durCol = pal.Orange
				durAttr = vt.AttrBold
			}
		}
		durW := runewidth.StringWidth(durStr)
		rightLimit := r.X + r.W - 1
		if durW > 0 && rightLimit-durW > gx+nameColW+6 {
			c.Screen.DrawText(rightLimit-durW, y, durW, durStr, durCol, bg, durAttr)
			rightLimit -= durW + 2
		}

		// 3) Pane name (Style 1: distinct bold accent color).
		nameX := gx + 2
		nameCol := pal.Cyan
		if row.isShell {
			nameCol = pal.Violet
		}
		if isCur {
			nameCol = pal.Text
		}
		drawNameW := min(nameColW, max(0, rightLimit-nameX))
		if drawNameW > 0 {
			c.Screen.DrawTruncated(nameX, y, drawNameW, domain.WaitingMark(row.pane)+row.name, nameCol, bg, vt.AttrBold)
		}

		// 4) Last prompt summary (Style 2: spans the rest of the single line).
		promptX := nameX + drawNameW + 2
		promptW := max(0, rightLimit-promptX)
		if promptW > 0 {
			pCol := pal.TextDim
			var pAttr vt.Attr
			if isCur {
				pCol = pal.Text
			}
			if row.isEmpty {
				pCol = pal.Muted
				pAttr = vt.AttrItalic
			}
			c.Screen.DrawTruncated(promptX, y, promptW, row.summary, pCol, bg, pAttr)
		}
	}
}
