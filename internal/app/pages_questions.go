package app

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/vt"
)

type questionGroup struct {
	id        string
	title     string
	taskID    string
	paneID    string
	questions []domain.Record
	openCount int
}

// questionGroups organizes questions into logical batch groups so multi-question
// prompts from an agent/task/pane can be read and answered together on one page.
func (a *App) questionGroups() []questionGroup {
	filter := a.ui.qFilter
	if filter == "" {
		filter = "open"
	}
	needle := strings.ToLower(strings.TrimSpace(a.ui.searchBuf.String()))

	var matching []domain.Record
	for _, q := range a.ui.cache.questions {
		st := q.StringProp("status")
		switch filter {
		case "open":
			if st != "open" {
				continue
			}
		case "answered":
			if st != "answered" && st != "dismissed" {
				continue
			}
		}
		if needle != "" {
			hay := strings.ToLower(q.Title() + " " + q.StringProp("details") + " " + q.StringProp("groupTitle") + " " + q.StringProp("answer"))
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		matching = append(matching, q)
	}
	if len(matching) == 0 {
		return nil
	}

	if !a.settingBool("ui.questions_grouped", true) {
		g := questionGroup{
			id:        "all",
			title:     "All Questions",
			questions: matching,
		}
		for _, q := range matching {
			if q.StringProp("status") == "open" {
				g.openCount++
			}
		}
		return []questionGroup{g}
	}

	byID := map[string]*questionGroup{}
	var order []string
	for _, q := range matching {
		gid := strings.TrimSpace(q.StringProp("groupId"))
		taskID := q.StringProp("taskId")
		paneID := q.StringProp("paneId")
		gtitle := strings.TrimSpace(q.StringProp("groupTitle"))
		if gid == "" {
			switch {
			case taskID != "" && paneID != "":
				gid = "tp:" + taskID + ":" + paneID
			case paneID != "":
				gid = "pane:" + paneID
			case taskID != "":
				gid = "task:" + taskID
			default:
				gid = "general"
			}
		}
		if gtitle == "" {
			var parts []string
			if tl := a.taskTitleByID(taskID); tl != "" {
				parts = append(parts, tl)
			}
			if pl := a.paneTitleByID(paneID); pl != "" {
				parts = append(parts, pl)
			}
			if len(parts) > 0 {
				gtitle = strings.Join(parts, " · ")
			} else if gid != "general" {
				gtitle = gid
			} else {
				gtitle = "General Questions"
			}
		}
		grp, ok := byID[gid]
		if !ok {
			grp = &questionGroup{
				id:     gid,
				title:  gtitle,
				taskID: taskID,
				paneID: paneID,
			}
			byID[gid] = grp
			order = append(order, gid)
		}
		if grp.title == "" && gtitle != "" {
			grp.title = gtitle
		}
		grp.questions = append(grp.questions, q)
		if q.StringProp("status") == "open" {
			grp.openCount++
		}
	}

	groups := make([]questionGroup, 0, len(order))
	for _, id := range order {
		grp := byID[id]
		sort.SliceStable(grp.questions, func(i, j int) bool {
			si := grp.questions[i].StringProp("status") == "open"
			sj := grp.questions[j].StringProp("status") == "open"
			if si != sj {
				return si
			}
			oi, oj := grp.questions[i].IntProp("groupOrder"), grp.questions[j].IntProp("groupOrder")
			if oi > 0 && oj > 0 && oi != oj {
				return oi < oj
			}
			if !grp.questions[i].CreatedAt.Equal(grp.questions[j].CreatedAt) {
				return grp.questions[i].CreatedAt.Before(grp.questions[j].CreatedAt)
			}
			return grp.questions[i].ID < grp.questions[j].ID
		})
		groups = append(groups, *grp)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if (groups[i].openCount > 0) != (groups[j].openCount > 0) {
			return groups[i].openCount > 0
		}
		if groups[i].openCount != groups[j].openCount {
			return groups[i].openCount > groups[j].openCount
		}
		return groups[i].id < groups[j].id
	})
	return groups
}

func (a *App) activeQuestionGroup() (questionGroup, bool) {
	groups := a.questionGroups()
	if len(groups) == 0 {
		return questionGroup{}, false
	}
	idx := clampIdx(a.ui.qGroupIdx, len(groups))
	a.ui.qGroupIdx = idx
	return groups[idx], true
}

func (a *App) focusedQuestionRecord() (domain.Record, bool) {
	grp, ok := a.activeQuestionGroup()
	if !ok || len(grp.questions) == 0 {
		return domain.Record{}, false
	}
	if a.ui.qItemIdx >= len(grp.questions) {
		return grp.questions[len(grp.questions)-1], true
	}
	return grp.questions[clampIdx(a.ui.qItemIdx, len(grp.questions))], true
}

func (a *App) groupDraftCount(grp questionGroup) int {
	n := 0
	for _, q := range grp.questions {
		if strings.TrimSpace(a.ui.qDrafts[q.ID]) != "" {
			n++
		}
	}
	return n
}

func (a *App) openQuestionsPageFor(rec domain.Record) {
	a.ui.page = pageQuestions
	a.ui.qSidebarFocus = false
	if rec.StringProp("status") != "open" && a.ui.qFilter == "open" {
		a.ui.qFilter = "all"
	}
	groups := a.questionGroups()
	for gi, grp := range groups {
		for qi, q := range grp.questions {
			if q.ID == rec.ID {
				a.ui.qGroupIdx = gi
				a.ui.qItemIdx = qi
				a.ui.qScroll = 0
				return
			}
		}
	}
}

func (a *App) startQuestionInlineEdit(q domain.Record) {
	initial := a.ui.qDrafts[q.ID]
	if initial == "" {
		initial = q.StringProp("answer")
	}
	a.ui.qEditing = true
	a.ui.qEditID = q.ID
	a.ui.qEditBuf.Set(initial)
	a.ui.majorMode = "insert"
	a.setStatus("Answering "+truncateTitle(q.Title(), 40)+" · Tab next Q · ctrl+s submit all", false)
}

func (a *App) saveQuestionInlineDraft() {
	if !a.ui.qEditing {
		return
	}
	val := a.ui.qEditBuf.String()
	if a.ui.qEditID != "" {
		if a.ui.qDrafts == nil {
			a.ui.qDrafts = map[string]string{}
		}
		if strings.TrimSpace(val) == "" {
			delete(a.ui.qDrafts, a.ui.qEditID)
		} else {
			a.ui.qDrafts[a.ui.qEditID] = val
		}
	}
	a.ui.qEditing = false
	a.ui.qEditID = ""
	a.ui.majorMode = "normal"
}

func (a *App) handleQuestionEditKey(k keymap.Key) {
	switch k.Name {
	case "esc":
		a.saveQuestionInlineDraft()
		a.setStatus("Draft saved · j/k move · S or ctrl+s submit all", false)
	case "alt+enter", "shift+enter", "ctrl+j":
		a.ui.qEditBuf.InsertText("\n")
	case "tab":
		a.saveQuestionInlineDraft()
		a.advanceQuestionInGroup(1, true)
	case "backtab":
		a.saveQuestionInlineDraft()
		a.advanceQuestionInGroup(-1, true)
	case "ctrl+s":
		a.saveQuestionInlineDraft()
		a.submitQuestionGroup()
	case "enter":
		if a.ui.pasting {
			a.ui.qEditBuf.InsertText("\n")
			return
		}
		a.saveQuestionInlineDraft()
		a.setStatus("Draft saved · Tab next Q · S or ctrl+s submit all", false)
	}
}

func (a *App) advanceQuestionInGroup(delta int, autoEdit bool) {
	grp, ok := a.activeQuestionGroup()
	if !ok || len(grp.questions) == 0 {
		return
	}
	total := len(grp.questions) + 1 // +1 for Submit All button row
	a.ui.qItemIdx = clampIdx(a.ui.qItemIdx+delta, total)
	if !autoEdit || a.ui.qItemIdx >= len(grp.questions) {
		return
	}
	nextQ := grp.questions[a.ui.qItemIdx]
	if len(extractStringSlice(nextQ.Props["choices"])) == 0 {
		a.startQuestionInlineEdit(nextQ)
	}
}

func (a *App) selectQuestionChoice(q domain.Record, choice string) {
	if a.ui.qDrafts == nil {
		a.ui.qDrafts = map[string]string{}
	}
	a.ui.qDrafts[q.ID] = choice
	a.setStatus(fmt.Sprintf("Drafted %q · Tab next Q · S or ctrl+s submit all", truncateTitle(choice, 36)), false)
}

func (a *App) questionHorizontal(step int) {
	if a.ui.qSidebarFocus {
		if step > 0 {
			a.ui.qSidebarFocus = false
			a.setStatus("Focus -> Question Group Sheet", false)
		}
		return
	}
	grp, ok := a.activeQuestionGroup()
	if ok && a.ui.qItemIdx < len(grp.questions) {
		q := grp.questions[a.ui.qItemIdx]
		choices := extractStringSlice(q.Props["choices"])
		if len(choices) > 0 {
			cur := a.ui.qDrafts[q.ID]
			if cur == "" {
				cur = q.StringProp("answer")
			}
			pos := -1
			for i, c := range choices {
				if c == cur {
					pos = i
					break
				}
			}
			var nextIdx int
			if pos < 0 {
				if step >= 0 {
					nextIdx = 0
				} else {
					nextIdx = len(choices) - 1
				}
			} else {
				nextIdx = ((pos+step)%len(choices) + len(choices)) % len(choices)
			}
			a.selectQuestionChoice(q, choices[nextIdx])
			return
		}
	}
	if step < 0 {
		a.ui.qSidebarFocus = true
		a.setStatus("Focus -> Question Groups", false)
	}
}

func (a *App) submitQuestionGroup() {
	grp, ok := a.activeQuestionGroup()
	if !ok || len(grp.questions) == 0 {
		a.setStatus("No question group selected", true)
		return
	}
	var payload []any
	var submittedIDs []string
	for _, q := range grp.questions {
		ans := strings.TrimSpace(a.ui.qDrafts[q.ID])
		if ans == "" {
			continue
		}
		payload = append(payload, map[string]any{
			"id":     q.ID,
			"answer": ans,
		})
		submittedIDs = append(submittedIDs, q.ID)
	}
	if len(payload) == 0 {
		a.setStatus("No drafted answers in this group yet — press i/enter or 1-9 to answer", true)
		return
	}
	a.runAction("question.answer_batch", map[string]any{"answers": payload})
	if !a.ui.statusIsErr {
		for _, id := range submittedIDs {
			delete(a.ui.qDrafts, id)
		}
		a.ui.qItemIdx = 0
		a.ui.qScroll = 0
	}
}

func (a *App) handleQuestionsNormalKey(k keymap.Key) bool {
	switch k.Name {
	case "f":
		switch a.ui.qFilter {
		case "open":
			a.ui.qFilter = "all"
		case "all":
			a.ui.qFilter = "answered"
		default:
			a.ui.qFilter = "open"
		}
		a.ui.qGroupIdx = 0
		a.ui.qItemIdx = 0
		a.ui.qScroll = 0
		a.setStatus("Questions filter -> "+a.ui.qFilter, false)
		return true
	case "ctrl+s", "S":
		a.submitQuestionGroup()
		return true
	case "tab":
		if a.ui.qSidebarFocus {
			a.ui.qSidebarFocus = false
			return true
		}
		a.advanceQuestionInGroup(1, false)
		return true
	case "backtab":
		if !a.ui.qSidebarFocus {
			a.advanceQuestionInGroup(-1, false)
			return true
		}
		return false
	}

	if a.ui.qSidebarFocus {
		if k.Name == "enter" || k.Name == "l" || k.Name == "right" {
			a.ui.qSidebarFocus = false
			return true
		}
		return false
	}

	grp, ok := a.activeQuestionGroup()
	if !ok || len(grp.questions) == 0 {
		return false
	}

	// Submit button row at the bottom of the group
	if a.ui.qItemIdx >= len(grp.questions) {
		if k.Name == "enter" || k.Name == "space" {
			a.submitQuestionGroup()
			return true
		}
		return false
	}

	q := grp.questions[a.ui.qItemIdx]
	choices := extractStringSlice(q.Props["choices"])

	// Direct 1..9 quick choice selection when no count prefix is active
	if len(choices) > 0 && len(k.Name) == 1 && k.Name[0] >= '1' && k.Name[0] <= '9' && a.ui.vimCount == 0 {
		n, _ := strconv.Atoi(k.Name)
		if n >= 1 && n <= len(choices) {
			a.selectQuestionChoice(q, choices[n-1])
			return true
		}
	}

	switch k.Name {
	case "i", "a", "A", "enter":
		a.startQuestionInlineEdit(q)
		return true
	case "space":
		if len(choices) > 0 {
			a.questionHorizontal(1)
			return true
		}
		a.startQuestionInlineEdit(q)
		return true
	case "c":
		if _, has := a.ui.qDrafts[q.ID]; has {
			delete(a.ui.qDrafts, q.ID)
			a.setStatus("Cleared draft on "+truncateTitle(q.Title(), 32), false)
			return true
		}
	}
	return false
}

// drawQuestionsPage renders the dedicated [8] Questions workspace page:
// Left sidebar of question groups + right scrollable multi-question sheet
// with full wrapped text, inline choice pickers, inline multi-line answer boxes,
// and one-key batch submission.
func (a *App) drawQuestionsPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 10 {
		return
	}
	groups := a.questionGroups()

	sideW := max(24, min(36, r.W*30/100))
	sideRect := render.Rect{X: r.X, Y: r.Y, W: sideW, H: r.H}
	mainRect := render.Rect{X: r.X + sideW, Y: r.Y, W: r.W - sideW, H: r.H}

	// 1. Left Sidebar: Question Groups
	a.screen.FillRect(sideRect, ' ', pal.Text, pal.Surface, 0)
	a.screen.DrawVLine(sideRect.X+sideRect.W-1, sideRect.Y, sideRect.H, pal.Border, pal.Surface)
	if a.ui.qSidebarFocus {
		for ry := sideRect.Y; ry < sideRect.Y+sideRect.H; ry++ {
			a.screen.SetCell(sideRect.X+sideRect.W-1, ry, vt.Cell{Rune: '▐', FG: pal.Focus, BG: pal.Surface, Width: 1})
		}
	}
	sx := sideRect.X + 2
	sw := sideRect.W - 3
	sy := sideRect.Y + 1

	hdr := "QUESTION GROUPS"
	if a.ui.qSidebarFocus {
		a.screen.DrawBadge(sx, sy, sx+sw, hdr+" · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		a.screen.DrawTruncated(sx, sy, sw, hdr, pal.Blue, pal.Surface, vt.AttrBold)
	}
	sy++

	// Filter pills: [open] [all] [answered]
	fx := sx
	for _, flt := range []struct{ id, label string }{
		{"open", "Open"},
		{"all", "All"},
		{"answered", "Done"},
	} {
		active := a.ui.qFilter == flt.id || (a.ui.qFilter == "" && flt.id == "open")
		if active {
			fx = a.screen.DrawBadge(fx, sy, sx+sw, flt.label, pal.Bg, pal.Accent, true) + 1
		} else {
			fx = a.screen.DrawBadge(fx, sy, sx+sw, flt.label, pal.Muted, pal.SurfaceHi, false) + 1
		}
	}
	sy++
	a.screen.DrawTruncated(sx, sy, sw, "f filter · h/l switch pane", pal.Muted, pal.Surface, 0)
	sy += 2

	if len(groups) == 0 {
		a.screen.DrawTruncated(sx, sy, sw, "No "+a.ui.qFilter+" questions.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		gCur := clampIdx(a.ui.qGroupIdx, len(groups))
		a.ui.qGroupIdx = gCur
		avail := max(1, (sideRect.Y+sideRect.H-1)-sy)
		rowH := 2
		maxVis := max(1, avail/rowH)
		start := a.computeScrollWindow("q_groups", gCur, len(groups), maxVis)
		rendered := 0
		for i := start; i < len(groups) && sy+1 < sideRect.Y+sideRect.H; i++ {
			g := groups[i]
			rendered++
			selected := i == gCur
			bg := pal.Surface
			if selected {
				bg = pal.FocusBg
				a.screen.FillRect(render.Rect{X: sideRect.X, Y: sy, W: sideRect.W - 1, H: 2}, ' ', pal.Text, bg, 0)
				if a.ui.qSidebarFocus {
					a.screen.SetCell(sideRect.X, sy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
					a.screen.SetCell(sideRect.X, sy+1, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				} else {
					a.screen.SetCell(sideRect.X, sy, vt.Cell{Rune: '▍', FG: pal.Accent, BG: bg, Width: 1})
				}
			}
			groupStarred := false
			for _, q := range g.questions {
				if q.BoolProp("starred") {
					groupStarred = true
					break
				}
			}
			gx := a.drawStarGutter(sx, sy, groupStarred, bg, pal)
			a.drawStarGutter(sx, sy+1, false, bg, pal)
			dot, dotCol := "✓", pal.Emerald
			if g.openCount > 0 {
				dot, dotCol = "●", pal.Amber
			}
			a.screen.DrawText(gx, sy, 2, dot, dotCol, bg, vt.AttrBold)
			titleFG, titleAttr := starredTextStyle(groupStarred, pal.Text, vt.AttrBold, pal)
			a.screen.DrawTruncated(gx+2, sy, max(sw-starGutterWidth-2, 6), g.title, titleFG, bg, titleAttr)
			meta := fmt.Sprintf("%d open / %d total", g.openCount, len(g.questions))
			if dc := a.groupDraftCount(g); dc > 0 {
				meta += fmt.Sprintf(" · ✎%d", dc)
			}
			a.screen.DrawTruncated(gx+2, sy+1, max(sw-starGutterWidth-2, 6), meta, pal.Muted, bg, 0)
			sy += 2
		}
		a.drawScrollBadge(sideRect.X+sideRect.W-2, sideRect.Y+1, start, rendered, len(groups), pal, pal.Surface)
	}

	// 2. Right Main Pane: Full Grouped Question Sheet
	px := mainRect.X + 2
	pw := mainRect.W - 4
	py := mainRect.Y + 1
	bottomY := mainRect.Y + mainRect.H - 2

	if len(groups) == 0 {
		a.screen.DrawText(px, py, pw, "Questions Workspace", pal.Accent, pal.Bg, vt.AttrBold)
		a.screen.DrawText(px, py+2, pw, "No questions match the current filter. Press f to switch filter (open/all/answered), or n to record a question.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	grp := groups[clampIdx(a.ui.qGroupIdx, len(groups))]
	drafted := a.groupDraftCount(grp)

	// Header row with group title + task/pane badges + drafted badge
	hx := a.screen.DrawTruncated(px, py, max(pw-32, 16), "? "+grp.title, pal.Accent, pal.Bg, vt.AttrBold) + 1
	if tl := a.taskTitleByID(grp.taskID); tl != "" && hx < px+pw-12 {
		hx = a.screen.DrawBadge(hx, py, px+pw, "◆ "+truncateTitle(tl, 20), pal.Bg, pal.Amber, true) + 1
	}
	if pl := a.paneTitleByID(grp.paneID); pl != "" && hx < px+pw-10 {
		hx = a.screen.DrawBadge(hx, py, px+pw, "▸ "+truncateTitle(pl, 16), pal.Bg, pal.Cyan, true) + 1
	}
	py++
	summaryLine := fmt.Sprintf("%d question(s) in group · %d open · %d drafted", len(grp.questions), grp.openCount, drafted)
	if a.ui.qEditing {
		summaryLine = "INSERT · typing answer inline · Tab next question · alt+enter newline · ctrl+s submit all"
	}
	a.screen.DrawTruncated(px, py, pw, summaryLine, pal.Muted, pal.Bg, 0)
	py++
	a.screen.DrawHLine(px, py, pw, pal.Border, pal.Bg)
	py++

	// Measure every question card + bottom submit row so variable-height scroll keeps the focused card visible.
	totalItems := len(grp.questions) + 1
	cur := clampIdx(a.ui.qItemIdx, totalItems)
	a.ui.qItemIdx = cur

	innerW := max(pw-4, 16)
	cardHeights := make([]int, totalItems)
	for i, q := range grp.questions {
		cardHeights[i] = a.measureQuestionCard(q, innerW)
	}
	cardHeights[len(grp.questions)] = 3 // Submit All button card

	availH := max(4, bottomY-py)
	if cur < a.ui.qScroll {
		a.ui.qScroll = cur
	}
	for a.ui.qScroll < cur {
		used := 0
		for i := a.ui.qScroll; i <= cur; i++ {
			used += cardHeights[i] + 1
		}
		if used <= availH {
			break
		}
		a.ui.qScroll++
	}

	rendered := 0
	for i := a.ui.qScroll; i < totalItems; i++ {
		h := cardHeights[i]
		if py+3 > bottomY {
			break
		}
		if py+h > bottomY {
			if i == cur {
				h = bottomY - py
			} else {
				break
			}
		}
		rendered++
		focused := !a.ui.qSidebarFocus && !a.tasksModalOpen() && i == cur
		if i == len(grp.questions) {
			a.drawQuestionSubmitCard(render.Rect{X: px, Y: py, W: pw, H: h}, drafted, len(grp.questions), focused, pal)
		} else {
			a.drawQuestionCard(render.Rect{X: px, Y: py, W: pw, H: h}, i+1, grp.questions[i], focused, pal)
		}
		py += h + 1
	}
	a.drawScrollBadge(px+pw, mainRect.Y+1, a.ui.qScroll, rendered, totalItems, pal, pal.Bg)

	// Sticky footer bar
	foot := "j/k move · i/enter answer inline · 1-9/h/l pick choice · tab next Q · S / ctrl+s submit all · c clear draft · x dismiss · f filter"
	if a.ui.qEditing {
		foot = "INSERT · tab next Q · shift+tab prev Q · alt+enter newline · enter/esc save draft · ctrl+s submit all"
	}
	a.screen.DrawTruncated(px, bottomY, pw, foot, pal.Muted, pal.Bg, 0)
}

func (a *App) measureQuestionCard(q domain.Record, innerW int) int {
	titleLines := wrapMultiline(questionFullText(q), max(innerW-14, 12))
	detailLines := wrapMultiline(q.StringProp("details"), innerW)
	choices := extractStringSlice(q.Props["choices"])
	editing := a.ui.qEditing && a.ui.qEditID == q.ID

	ansText := a.ui.qDrafts[q.ID]
	if editing {
		ansText = a.ui.qEditBuf.String()
	} else if ansText == "" {
		ansText = q.StringProp("answer")
	}
	ansLines := wrapMultiline(ansText, max(innerW-4, 10))
	if editing {
		wrapped, _, _ := wrapComposerText(ansText, a.ui.qEditBuf.Cursor(), max(innerW-4, 10))
		ansLines = wrapped
	}
	ansH := max(1, min(len(ansLines), 6))
	if editing {
		ansH = max(2, min(len(ansLines), 6))
	}

	h := 2 // top+bottom border
	h += max(1, len(titleLines))
	h += len(detailLines)
	if len(choices) > 0 {
		h += len(choices)
	}
	h += 1 + ansH // answer label/box
	return max(5, h)
}

func (a *App) drawQuestionCard(box render.Rect, num int, q domain.Record, focused bool, pal render.Palette) {
	editing := a.ui.qEditing && a.ui.qEditID == q.ID
	draft := a.ui.qDrafts[q.ID]
	saved := q.StringProp("answer")
	st := q.StringProp("status")

	bg := pal.Surface
	border := pal.Border
	if st == "open" && draft == "" {
		border = pal.Amber
	}
	if draft != "" {
		border = pal.Cyan
	}
	if focused {
		bg = pal.FocusBg
		border = pal.Focus
	}
	if editing {
		border = pal.Emerald
	}
	a.screen.DrawBox(box, border, bg, true)
	if focused {
		for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
			a.screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: border, BG: bg, Width: 1})
		}
	}

	x := box.X + 2
	iw := max(box.W-4, 10)
	y := box.Y + 1
	maxY := box.Y + box.H - 1

	// Question number + status badge + wrapped question title
	badgeTxt, badgeBG := strings.ToUpper(st), pal.SemanticColor(st)
	if editing {
		badgeTxt, badgeBG = "EDITING", pal.Emerald
	} else if strings.TrimSpace(draft) != "" {
		badgeTxt, badgeBG = "DRAFTED", pal.Cyan
	}
	qPrefix := fmt.Sprintf("Q%d", num)
	bx := a.screen.DrawBadge(x, y, x+iw, qPrefix, pal.Bg, pal.Accent, true) + 1
	bx = a.screen.DrawBadge(bx, y, x+iw, badgeTxt, pal.Bg, badgeBG, true) + 1

	firstW := max(x+iw-bx, 10)
	titleLines := wrapMultiline(questionFullText(q), firstW)
	if len(titleLines) > 0 && y < maxY {
		a.screen.DrawText(bx, y, firstW, titleLines[0], pal.Text, bg, vt.AttrBold)
		y++
		for _, tl := range titleLines[1:] {
			if y >= maxY {
				break
			}
			a.screen.DrawText(x, y, iw, tl, pal.Text, bg, vt.AttrBold)
			y++
		}
	}

	// Wrapped details / context
	if details := q.StringProp("details"); details != "" && y < maxY {
		for _, dl := range wrapMultiline(details, iw) {
			if y >= maxY {
				break
			}
			a.screen.DrawText(x, y, iw, dl, pal.Muted, bg, vt.AttrItalic)
			y++
		}
	}

	// Inline numbered choices (1..9 quick pick!)
	choices := extractStringSlice(q.Props["choices"])
	recChoice := q.StringProp("recommended")
	activeAns := draft
	if activeAns == "" {
		activeAns = saved
	}
	for ci, ch := range choices {
		if y >= maxY-1 {
			break
		}
		isSel := ch == activeAns
		marker := "○"
		fg := pal.TextDim
		var attrs vt.Attr
		if isSel {
			marker = "●"
			fg = pal.Emerald
			attrs = vt.AttrBold
		}
		line := fmt.Sprintf(" %s %d. %s", marker, ci+1, ch)
		if recChoice != "" && ch == recChoice {
			line += "  ★ recommended"
		}
		a.screen.DrawTruncated(x, y, iw, line, fg, bg, attrs)
		y++
	}

	// Inline answer box (live wrapped multi-line editor when editing, else wrapped draft/answer)
	if y >= maxY {
		return
	}
	ansLabel := "Answer:"
	if editing {
		ansLabel = "Answer (INSERT · Tab next · ctrl+s submit):"
	} else if draft != "" {
		ansLabel = "Drafted answer (pending ctrl+s submit):"
	} else if saved != "" {
		ansLabel = "Submitted answer (i/enter to revise):"
	}
	a.screen.DrawTruncated(x, y, iw, ansLabel, pal.Blue, bg, vt.AttrBold)
	y++

	remH := maxY - y
	if remH <= 0 {
		return
	}
	edW := max(iw-2, 10)
	if editing {
		a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: remH}, ' ', pal.Text, pal.Bg, 0)
		wrapped, curRow, curCol := wrapComposerText(a.ui.qEditBuf.String(), a.ui.qEditBuf.Cursor(), edW)
		scrollRow := 0
		if curRow >= remH {
			scrollRow = curRow - remH + 1
		}
		for row := 0; row < remH; row++ {
			idx := scrollRow + row
			if idx >= len(wrapped) {
				break
			}
			a.screen.DrawText(x+1, y+row, edW, wrapped[idx], pal.Amber, pal.Bg, vt.AttrBold)
		}
		a.screen.SetCursor(x+1+min(curCol, edW-1), y+(curRow-scrollRow), true)
		return
	}

	displayText := draft
	displayFG := pal.Cyan
	if displayText == "" {
		displayText = saved
		displayFG = pal.Emerald
	}
	if strings.TrimSpace(displayText) == "" {
		hint := "press i / enter to type answer inline"
		if len(choices) > 0 {
			hint = "press 1-" + strconv.Itoa(len(choices)) + " or h/l to pick choice, or i/enter for custom answer"
		}
		a.screen.DrawTruncated(x+1, y, edW, hint, pal.Muted, bg, vt.AttrItalic)
		return
	}
	lines := wrapMultiline(displayText, edW)
	for row := 0; row < remH && row < len(lines); row++ {
		line := lines[row]
		if row == remH-1 && len(lines) > remH {
			more := fmt.Sprintf(" (+%d more)", len(lines)-remH)
			line = truncateTitle(line, max(edW-len(more), 4)) + more
		}
		a.screen.DrawText(x+1, y+row, edW, line, displayFG, bg, 0)
	}
}

func (a *App) drawQuestionSubmitCard(box render.Rect, drafted, total int, focused bool, pal render.Palette) {
	bg := pal.Surface
	border := pal.Border
	fg := pal.Muted
	if drafted > 0 {
		border = pal.Emerald
		fg = pal.Emerald
	}
	if focused {
		bg = pal.FocusBg
		border = pal.Focus
		fg = pal.Text
	}
	a.screen.DrawBox(box, border, bg, true)
	label := fmt.Sprintf("✓ Submit All Drafted Answers (%d / %d)  ·  Enter / S / ctrl+s", drafted, total)
	if drafted == 0 {
		label = fmt.Sprintf("○ No drafted answers yet (0 / %d) — answer questions above then press S / ctrl+s", total)
	}
	a.screen.DrawTruncated(box.X+2, box.Y+1, max(box.W-4, 10), label, fg, bg, vt.AttrBold)
}
