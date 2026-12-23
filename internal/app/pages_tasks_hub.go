package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (a *App) drawTasksPage(r render.Rect, p render.Palette) {
	u := a.ui
	idx := a.hubIndex()
	views := taskViews(u.cache.tasks, idx)
	tasks := a.visibleTasks()
	u.taskIdx = clampIdx(u.taskIdx, len(tasks))
	split := a.hubSplit()
	if !split {
		u.taskHubFocus = false
	}
	if u.composingTask != "" && (!split || len(tasks) == 0 || tasks[u.taskIdx].ID != u.composingTask) {
		a.stopHubInput()
	}
	a.screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', p.Text, p.Surface, 0)
	tx := a.screen.DrawText(r.X+1, r.Y, min(7, r.W), "Tasks ", p.Text, p.Surface, vt.AttrBold) + 1
	maxX := r.X + r.W - 1
	for i, v := range views {
		if tx >= maxX {
			break
		}
		label := fmt.Sprintf("%s (%d)", viewLabels[i], len(v))
		if i == u.taskView {
			tx = a.screen.DrawBadge(tx, r.Y, maxX, "["+label+"]", p.Bg, p.Accent, true) + 1
		} else {
			fg := p.TextDim
			var attr vt.Attr
			if i == 2 && len(v) > 0 {
				fg = p.Amber
				attr = vt.AttrBold
			}
			tx = a.screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), label, fg, p.Surface, attr) + 2
		}
	}
	todayCnt := len(a.todayTasksForDate(todayISO()))
	if tx < maxX {
		tLbl := fmt.Sprintf("☀ Today (%d)", todayCnt)
		if u.taskTodayOnly {
			d := u.taskTodayDate
			if d == "" {
				d = todayISO()
			}
			if d != todayISO() {
				tLbl = fmt.Sprintf("☀ %s (%d)", d, len(tasks))
			}
			tx = a.screen.DrawBadge(tx, r.Y, maxX, "["+tLbl+"]", p.Bg, p.Amber, true) + 1
		} else {
			tx = a.screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), tLbl, p.Amber, p.Surface, 0) + 2
		}
	}
	if tx+6 < maxX {
		a.screen.DrawTruncated(tx, r.Y, maxX-tx, "· alt+v view · Y today · g y Today · E expand · m msg", p.Muted, p.Surface, 0)
	}
	r.Y++
	r.H--
	if split {
		left := max(36, r.W*42/100)
		right := render.Rect{X: r.X + left, Y: r.Y, W: r.W - left, H: r.H}
		r.W = left
		if len(tasks) == 0 {
			a.screen.DrawVLine(right.X, right.Y, right.H, p.Border, p.Bg)
			a.screen.DrawTruncated(right.X+3, right.Y+1, max(0, right.W-4), "Select or create a task to inspect its lanes, panes, artifacts and thread.", p.Muted, p.Bg, vt.AttrItalic)
		} else {
			t := tasks[u.taskIdx]
			a.drawHub(right, p, t, idx[t.ID])
		}
	}
	if len(tasks) == 0 {
		msg := "No tasks yet. Press o or n to create your first task."
		if u.taskView != 0 || u.searchBuf.Len() > 0 || len(u.cache.tasks) > 0 {
			msg = "No tasks in " + viewLabels[u.taskView] + " view — alt+v switch · esc clear"
		}
		a.screen.DrawTruncated(r.X+1, r.Y, r.W-2, msg, p.Muted, p.Bg, vt.AttrItalic)
		return
	}
	a.drawTaskOutline(r, p, tasks, idx)
}

type taskOutlineBadge struct {
	text string
	col  vt.Color
	bold bool
}

type taskOutlineLayout struct {
	glyphX  int
	textX   int
	textW   int
	right   int
	hasTags bool
	badges  []taskOutlineBadge
	badgeW  int
	lines   []string
	curRow  int
	curCol  int
}

func (a *App) layoutTaskOutlineRow(r render.Rect, p render.Palette, t domain.Record, g hubGroups, selected, editing bool) taskOutlineLayout {
	level := max(1, t.IntProp("level"))
	glyphX := r.X + 1 + starGutterWidth + min(3*(level-1), max(0, r.W-42))
	textX := glyphX + 2
	if t.StringProp("todayDate") != "" || a.ui.taskTodayOnly {
		textX += 2
	}
	end := r.X + r.W - 1
	if editing {
		textW := max(1, end-textX)
		lines, curRow, curCol := wrapEditableText(a.ui.taskEditBuf.String(), a.ui.taskEditBuf.Cursor(), textW)
		return taskOutlineLayout{
			glyphX: glyphX,
			textX:  textX,
			textW:  textW,
			right:  end,
			lines:  lines,
			curRow: curRow,
			curCol: curCol,
		}
	}
	right := end
	if r.W >= 66 {
		right -= 12
	}
	var badges []taskOutlineBadge
	badgeW := 0
	if r.W >= 43 {
		open := 0
		for _, rec := range g[2] {
			if rec.Kind == "question" && rec.StringProp("status") == "open" {
				open++
			}
		}
		specs := []struct {
			n    int
			sym  string
			col  vt.Color
			bold bool
		}{
			{len(g[1]), "▸", p.Cyan, false},
			{len(g[0]), "⟳", p.Blue, false},
			{len(g[2]), "▤", p.Emerald, false},
			{len(g[3]), "≡", p.TextDim, false},
			{open, "?", p.Amber, true},
		}
		for _, sp := range specs {
			if sp.n > 0 {
				s := fmt.Sprintf("%s%d", sp.sym, sp.n)
				badges = append(badges, taskOutlineBadge{s, sp.col, sp.bold})
				badgeW += len([]rune(s)) + 1
			}
		}
		if badgeW > 0 && right-badgeW-4 > textX+10 {
			right -= badgeW
		} else {
			badges = nil
			badgeW = 0
		}
	}
	right -= 4
	textW := max(1, right-textX)
	hasTags := len(t.Tags()) > 0 && textW > 33
	if hasTags {
		textW -= 16
	}
	title := cmp.Or(t.StringProp("title"), "(empty task)")
	lines := []string{title}
	if selected {
		full := cmp.Or(t.TaskBody(), title)
		lines, _, _ = wrapEditableText(full, 0, textW)
	}
	return taskOutlineLayout{
		glyphX:  glyphX,
		textX:   textX,
		textW:   textW,
		right:   right,
		hasTags: hasTags,
		badges:  badges,
		badgeW:  badgeW,
		lines:   lines,
	}
}

func (a *App) drawTaskOutline(r render.Rect, p render.Palette, tasks []domain.Record, idx map[string]hubGroups) {
	strips := a.laneStrips()
	modalOpen := a.tasksModalOpen()
	start := a.computeVariableScrollWindow("tasks_page", a.ui.taskIdx, len(tasks), r.H, func(i, first int) int {
		t := tasks[i]
		selected := i == a.ui.taskIdx && !modalOpen
		editing := a.ui.taskEditing && t.ID == a.ui.taskEditID && !modalOpen
		lay := a.layoutTaskOutlineRow(r, p, t, idx[t.ID], selected, editing)
		h := max(1, len(lay.lines))
		if i > first && t.IntProp("level") <= 1 {
			h++
		}
		if len(strips[t.ID]) > 0 {
			h++
		}
		if !a.hubSplit() && selected {
			h += a.inlineDotRows(t)
		}
		return h
	})
	rendered := 0
	y, end := r.Y, r.X+r.W-1
	for i := start; i < len(tasks); i++ {
		t := tasks[i]
		level := max(1, t.IntProp("level"))
		if level == 1 && i > start {
			y++
		}
		if y >= r.Y+r.H {
			break
		}
		rendered++
		bg := p.Bg
		selected := i == a.ui.taskIdx && !modalOpen
		editing := a.ui.taskEditing && t.ID == a.ui.taskEditID && !modalOpen
		if selected {
			bg = p.SurfaceHi
			if !a.ui.taskHubFocus {
				bg = p.FocusBg
			}
		}
		lay := a.layoutTaskOutlineRow(r, p, t, idx[t.ID], selected, editing)
		avail := (r.Y + r.H) - y
		lineStart := 0
		if len(lay.lines) > avail && editing && lay.curRow >= avail {
			lineStart = lay.curRow - avail + 1
		}
		lineEnd := min(len(lay.lines), lineStart+avail)

		status := t.StringProp("status")
		starred := t.BoolProp("starred")
		glyph, col, _ := a.nounStyle("task", p)
		titleFG := p.Text
		titleAttr := vt.AttrBold
		if status == "done" {
			glyph = "✓"
			col = p.Muted
			titleFG = p.Muted
		} else {
			if status == "in_progress" {
				glyph = "●"
			}
			titleFG, titleAttr = starredTextStyle(starred, titleFG, titleAttr, p)
		}

		for li := lineStart; li < lineEnd; li++ {
			ry := y + (li - lineStart)
			if selected {
				if !a.ui.taskHubFocus {
					a.screen.DrawText(r.X, ry, 1, "▌", p.Focus, bg, vt.AttrBold)
				}
				a.screen.FillRect(render.Rect{X: r.X + 1, Y: ry, W: r.W - 2, H: 1}, ' ', p.Text, bg, 0)
			}
			a.drawStarGutter(r.X+1, ry, starred && li == 0, bg, p)
			if li == 0 {
				a.screen.DrawText(lay.glyphX, ry, 2, glyph, col, bg, 0)
				if td := t.StringProp("todayDate"); td != "" {
					if td == todayISO() {
						a.screen.DrawText(lay.glyphX+2, ry, 2, "☀", p.Amber, bg, vt.AttrBold)
					} else {
						a.screen.DrawText(lay.glyphX+2, ry, 2, "◌", p.Muted, bg, 0)
					}
				} else if a.ui.taskTodayOnly {
					// Assumed-today ancestor keeping a Today descendant anchored in its tree.
					a.screen.DrawText(lay.glyphX+2, ry, 2, "◌", p.Muted, bg, 0)
				}
				if !editing {
					rx := end
					if r.W >= 66 {
						rx -= 12
						a.screen.DrawTruncated(rx+1, ry, 11, status, p.SemanticColor(status), bg, 0)
					}
					if lay.badgeW > 0 {
						rx -= lay.badgeW
						bx := rx + 1
						for _, b := range lay.badges {
							var attr vt.Attr
							if b.bold {
								attr = vt.AttrBold
							}
							bx = a.screen.DrawText(bx, ry, len([]rune(b.text)), b.text, b.col, bg, attr) + 1
						}
					}
					rx -= 4
					a.screen.DrawText(rx+1, ry, 3, t.StringProp("priority"), p.SemanticColor(t.StringProp("priority")), bg, vt.AttrBold)
					if lay.hasTags {
						a.drawTagChips(lay.right-15, ry, lay.right-1, t.Tags(), p)
					}
				}
			}
			if editing {
				a.screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], p.Emerald, bg, vt.AttrBold)
				if li == lay.curRow {
					a.screen.SetCursor(lay.textX+min(lay.curCol, max(lay.textW-1, 0)), ry, true)
				}
			} else if selected {
				a.screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
			} else {
				a.screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
			}
		}
		y += lineEnd - lineStart
		if len(strips[t.ID]) > 0 && y < r.Y+r.H {
			sx := lay.textX
			for _, chip := range strips[t.ID] {
				for j, s := range chip {
					if sx >= end {
						break
					}
					mark, color := "▪", p.Muted
					switch s {
					case "passed", "done", "merged":
						color = p.Emerald
					case "running", "working", "active", "waiting":
						color = p.Amber
					case "review", "gate_api":
						color = p.Cyan
					case "blocked", "failed", "cancelled":
						color = p.Rose
					default:
						if j > 0 {
							mark = "▫"
						}
					}
					a.screen.DrawText(sx, y, 1, mark, color, p.Bg, 0)
					sx++
				}
				sx += 2
			}
			y++
		}
		if !a.hubSplit() && selected {
			if dotRows := a.inlineDotRows(t); dotRows > 0 && y+dotRows <= r.Y+r.H {
				a.drawInlineDots(r.X+2, y, r.W-3, dotRows, t, p.Bg, p)
				y += dotRows
			}
		}
	}
	if r.W >= 86 {
		a.drawScrollBadge(end, r.Y-1, start, rendered, len(tasks), p, p.Surface)
	}
}

type hubLine struct {
	owner     int
	starred   bool
	prefix    string
	prefixCol vt.Color
	prefixB   bool
	text      string
	textCol   vt.Color
	textAttr  vt.Attr
	tag       string
	tagCol    vt.Color
	meta      string
}

func stepGlyph(status string, p render.Palette) (string, vt.Color) {
	switch status {
	case "passed", "done", "merged":
		return "✓ ", p.Emerald
	case "running", "working", "active", "waiting":
		return "● ", p.Amber
	case "review", "gate_api":
		return "◉ ", p.Cyan
	case "failed", "blocked", "cancelled":
		return "✗ ", p.Rose
	default:
		return "○ ", p.Muted
	}
}

func (a *App) hubLines(r domain.Record, w int, p render.Palette) []hubLine {
	prop := r.StringProp
	detailed := a.ui.taskHubTab != 0
	switch r.Kind {
	case "turn":
		var lines []hubLine
		parts := []struct {
			label, text string
			lCol, tCol  vt.Color
			tAttr       vt.Attr
		}{
			{"[You] ", prop("prompt"), p.Cyan, p.Text, vt.AttrBold},
			{"[Agent · " + cmp.Or(prop("harness"), "agent") + "] ", prop("response"), p.Emerald, p.TextDim, 0},
		}
		for _, part := range parts {
			if part.text == "" {
				continue
			}
			if a.ui.feedExpanded[r.ID] {
				for li, wl := range wrapMultiline(part.text, max(10, w-len([]rune(part.label)))) {
					pref, pCol, pB := "  ", p.Muted, false
					if li == 0 {
						pref, pCol, pB = part.label, part.lCol, true
					}
					lines = append(lines, hubLine{prefix: pref, prefixCol: pCol, prefixB: pB, text: wl, textCol: part.tCol, textAttr: part.tAttr})
				}
			} else {
				first := strings.SplitN(part.text, "\n", 2)[0]
				lines = append(lines, hubLine{prefix: part.label, prefixCol: part.lCol, prefixB: true, text: first, textCol: part.tCol, textAttr: part.tAttr})
			}
		}
		if len(lines) == 0 {
			lines = append(lines, hubLine{text: r.Title(), textCol: p.Text})
		}
		if detailed {
			pref, pCol := "  ", p.Muted
			if r.BoolProp("unread") {
				pref, pCol = "● ", p.Amber
			}
			st := prop("status")
			meta := a.paneTitleByID(prop("paneId"))
			if meta != "" {
				meta = "· " + meta
			}
			lines = append(lines, hubLine{prefix: pref, prefixCol: pCol, prefixB: true, tag: st, tagCol: p.SemanticColor(st), meta: meta})
		}
		return lines
	case "pane":
		status := "exited"
		if info, ok := a.mux.Get(r.ID); ok && info.Alive {
			status = info.Status
		}
		meta := strings.TrimSpace(prop("harness") + " " + prop("model"))
		lines := []hubLine{{
			prefix: "▸ ", prefixCol: p.SemanticColor(status), prefixB: true,
			text: r.Title(), textCol: p.Text, textAttr: vt.AttrBold,
			tag: "[" + status + "]", tagCol: p.SemanticColor(status), meta: meta,
		}}
		if detailed && prop("cwd") != "" {
			lines = append(lines, hubLine{prefix: "  ", prefixCol: p.Muted, text: prop("cwd"), textCol: p.Muted})
		}
		if status != "exited" {
			tail, _ := a.mux.RecentLines(r.ID, 4)
			if len(tail) == 0 {
				lines = append(lines, hubLine{prefix: "  │ ", prefixCol: p.Border, text: "(awaiting agent output…)", textCol: p.Muted, textAttr: vt.AttrItalic})
			} else {
				if !detailed {
					tail = tail[len(tail)-1:]
				}
				for _, tl := range tail {
					lines = append(lines, hubLine{prefix: "  │ ", prefixCol: p.Border, text: tl, textCol: p.TextDim})
				}
			}
		}
		return lines
	case "lane", "run":
		st := cmp.Or(prop("laneStatus"), prop("status"))
		pref, pCol := "∥ ", p.Cyan
		if r.Kind == "run" {
			pref, pCol = "⟳ ", p.Blue
		}
		if prop("parentId") != "" {
			pref, pCol = "  └ ", p.Muted
		}
		meta := strings.TrimSpace(prop("currentStep") + " " + prop("branch"))
		lines := []hubLine{{
			prefix: pref, prefixCol: pCol, prefixB: prop("parentId") == "",
			text: r.Title(), textCol: p.Text, textAttr: vt.AttrBold,
			tag: st, tagCol: p.SemanticColor(st), meta: meta,
		}}
		if detailed {
			for _, s := range pipeline.ParseStepLogs(r) {
				sg, sc := stepGlyph(s.Status, p)
				lines = append(lines, hubLine{prefix: "  " + sg, prefixCol: sc, text: s.Name, textCol: p.TextDim, tag: s.Status, tagCol: sc})
			}
			if id := hubPaneID(r); id != "" {
				lines = append(lines, hubLine{prefix: "  ▸ ", prefixCol: p.Cyan, text: a.paneTitleByID(id), textCol: p.Cyan})
			}
			for _, wt := range a.ui.cache.worktrees {
				if wt.ID == prop("worktreeId") || wt.StringProp("runId") == r.ID || (prop("taskId") != "" && wt.StringProp("taskId") == prop("taskId")) {
					lines = append(lines, hubLine{prefix: "  ⎇ ", prefixCol: p.Muted, text: strings.TrimSpace(wt.StringProp("branch") + " " + wt.StringProp("path")), textCol: p.Muted})
				}
			}
		}
		return lines
	}
	icon, nCol, _ := a.nounStyle(r.Kind, p)
	prefix := icon + " "
	prefixW := runewidth.StringWidth(prefix)
	st := prop("status")
	lines := []hubLine{{
		prefix: prefix, prefixCol: nCol, prefixB: true,
		text: r.Title(), textCol: p.Text, textAttr: vt.AttrBold,
		tag: st, tagCol: p.SemanticColor(st),
	}}
	titleTrim := strings.TrimSpace(r.Title())
	detail := ""
	for _, cand := range []string{
		prop("path"), prop("details"), prop("summary"),
		prop("url"), prop("body"), prop("answer"), prop("code"),
	} {
		if s := strings.TrimSpace(cand); s != "" && s != titleTrim {
			detail = s
			break
		}
	}
	if detail == "" {
		// Wrap a URL/path that equals the title when it would otherwise truncate on line 1.
		titleCap := max(8, w-prefixW)
		if st != "" {
			titleCap = max(8, titleCap-runewidth.StringWidth(st)-2)
		}
		if fallback := strings.TrimSpace(cmp.Or(prop("path"), prop("url"))); fallback != "" && runewidth.StringWidth(fallback) > titleCap {
			detail = fallback
		}
	}
	if detail != "" {
		indent := strings.Repeat(" ", prefixW)
		detailW := max(8, w-prefixW)
		var wrapped []string
		for _, wl := range wrapMultiline(detail, detailW) {
			if strings.TrimSpace(wl) != "" {
				wrapped = append(wrapped, wl)
			}
		}
		maxLines := 4
		if detailed {
			maxLines = 12
		}
		if len(wrapped) > maxLines {
			last := wrapped[maxLines-1]
			if runewidth.StringWidth(last)+1 > detailW {
				last = runewidth.Truncate(last, detailW, "…")
			} else {
				last += "…"
			}
			wrapped = append(wrapped[:maxLines-1], last)
		}
		for _, wl := range wrapped {
			lines = append(lines, hubLine{
				prefix: indent, prefixCol: p.Muted,
				text: wl, textCol: p.Muted,
			})
		}
	}
	return lines
}

func (a *App) drawHub(r render.Rect, p render.Palette, t domain.Record, groups hubGroups) {
	if r.W < 6 || r.H < 3 {
		return
	}
	x, y, w := r.X+3, r.Y, r.W-4
	active := a.hubFocused()
	border := p.Border
	if active {
		border = p.Focus
	}
	a.screen.DrawVLine(r.X, r.Y, r.H, border, p.Bg)

	// Band 1: Hero Task Header (glyph + full wrapped body + semantic status & priority pills)
	status := t.StringProp("status")
	prio := t.StringProp("priority")
	tGlyph, tCol, _ := a.nounStyle("task", p)
	if status == "done" {
		tGlyph, tCol = "✓", p.Muted
	} else if status == "in_progress" {
		tGlyph = "●"
	}
	maxX := x + w
	pillReserve := len(status) + len(prio) + 12
	firstW := max(8, w-pillReserve-2)
	fullTitle := cmp.Or(t.TaskBody(), t.Title())
	hdrLines, _, _ := wrapEditableText(fullTitle, 0, firstW)
	maxHdrLines := min(len(hdrLines), max(1, min(4, r.H/4)))
	for hi := 0; hi < maxHdrLines; hi++ {
		if hi == 0 {
			hx := a.screen.DrawText(x, y, 2, tGlyph+" ", tCol, p.Bg, vt.AttrBold)
			hx = a.screen.DrawText(hx, y, firstW, hdrLines[0], p.Text, p.Bg, vt.AttrBold) + 2
			if status != "" && hx < maxX-4 {
				hx = a.screen.DrawBadge(hx, y, maxX, "["+status+"]", p.Bg, p.SemanticColor(status), true) + 1
			}
			if prio != "" && hx < maxX-2 {
				a.screen.DrawBadge(hx, y, maxX, "["+prio+"]", p.Bg, p.SemanticColor(prio), true)
			}
		} else {
			if hi == maxHdrLines-1 && maxHdrLines < len(hdrLines) {
				a.screen.DrawTruncated(x+2, y, max(8, w-2), hdrLines[hi]+"…", p.Text, p.Bg, vt.AttrBold)
			} else {
				a.screen.DrawText(x+2, y, max(8, w-2), hdrLines[hi], p.Text, p.Bg, vt.AttrBold)
			}
		}
		y++
	}

	// Hub Tab Bar (keeps live counts visible down to w >= 48)
	labels := []string{"Overview", "Lanes", "Panes", "Artifacts", "Thread"}
	if w >= 48 {
		for i, g := range groups {
			labels[i+1] += fmt.Sprintf("(%d)", len(g))
		}
	}
	gap := 2
	if w < 62 {
		gap = 1
	}
	tx := x
	for i, lbl := range labels {
		if tx >= maxX {
			break
		}
		if i == a.ui.taskHubTab {
			tabBG := p.Cyan
			if active && a.ui.composingTask == "" {
				tabBG = p.Focus
			}
			tx = a.screen.DrawBadge(tx, y, maxX, "["+lbl+"]", p.Bg, tabBG, true) + 1
		} else {
			fg := p.Muted
			if i > 0 && len(groups[i-1]) > 0 {
				fg = p.TextDim
			}
			tx = a.screen.DrawTruncated(tx, y, max(0, maxX-tx), lbl, fg, p.Bg, 0) + gap
		}
	}
	y++
	bottom := a.drawHubComposer(r, p, t)
	if bottom <= y {
		return
	}
	// Reserve Dots strip at the BOTTOM of Task Overview (below sections, above composer)
	// so users can focus and interact with linked Dots naturally.
	dotRows := a.inlineDotRows(t)
	dotsY := bottom
	if dotRows > 0 && bottom-y > dotRows+3 {
		dotsY = bottom - dotRows
		bottom = dotsY - 1 // 1-line divider between sections and bottom Dots strip
	} else {
		dotRows = 0
	}
	if bottom-y >= 4 {
		a.screen.DrawHLine(x, y, w, p.Border, p.Bg)
		y++
	}

	var lines []hubLine
	var thread domain.Ref // of the focused row
	row := 0
	avail := max(1, bottom-y)
	spaced := avail >= 14
	secHeads := []struct {
		sym, title string
		col        vt.Color
	}{
		{"∥ ", "LANES & RUNS", p.Cyan},
		{"▸ ", "AGENT PANES", p.Blue},
		{"▤ ", "ARTIFACTS & QUESTIONS", p.Emerald},
		{"≡ ", "AGENT THREAD", p.Accent},
	}
	emptyHints := []string{
		"No lanes or runs yet — r run pipeline",
		"No panes attached — a dispatch · m prompt",
		"No artifacts captured yet",
		"No agent messages yet — m compose",
	}
	for i, rs := range hubSections(groups, a.ui.taskHubTab, a.ui.hubExpandedSec) {
		if a.ui.taskHubTab != 0 && a.ui.taskHubTab != i+1 {
			continue
		}
		if a.ui.taskHubTab == 0 && len(lines) > 0 && spaced {
			lines = append(lines, hubLine{owner: -1})
		}
		if len(rs) == 0 {
			lines = append(lines, hubLine{owner: -1, text: emptyHints[i], textCol: p.Muted, textAttr: vt.AttrItalic})
			continue
		}
		if a.ui.taskHubTab == 0 {
			h := secHeads[i]
			total := len(groups[i])
			shown := len(rs)
			fold := "▾ "
			titleTxt := fmt.Sprintf("%s (%d)", h.title, total)
			if shown < total {
				fold = "▸ "
				titleTxt = fmt.Sprintf("%s (%d/%d · E expand)", h.title, shown, total)
			} else if a.ui.hubExpandedSec[i] && total > 4 {
				titleTxt = fmt.Sprintf("%s (%d · E collapse)", h.title, total)
			}
			lines = append(lines, hubLine{
				owner: -1, prefix: fold + h.sym, prefixCol: h.col, prefixB: true,
				text: titleTxt, textCol: h.col, textAttr: vt.AttrBold,
			})
		}
		for ri, rec := range rs {
			if a.ui.taskHubTab == 4 && ri > 0 && spaced {
				lines = append(lines, hubLine{owner: -1})
			}
			if row == a.ui.taskHubIdx {
				thread = rec.Ref()
			}
			recStarred := a.isRecordStarred(rec)
			for li, ln := range a.hubLines(rec, max(8, w-starGutterWidth), p) {
				ln.owner = row
				if li == 0 && recStarred {
					ln.starred = true
					ln.textCol, ln.textAttr = starredTextStyle(true, ln.textCol, ln.textAttr, p)
				}
				lines = append(lines, ln)
			}
			row++
		}
	}
	a.ui.taskHubIdx = clampIdx(a.ui.taskHubIdx, row)
	first := 0
	for i, ln := range lines {
		if ln.owner == a.ui.taskHubIdx {
			first = i
			break
		}
	}
	last := first
	for last+1 < len(lines) && lines[last+1].owner == a.ui.taskHubIdx {
		last++
	}
	// The reply box takes blank lines below its thread.
	replyAt, replyBox := last+1, render.Rect{X: x + starGutterWidth, W: w - starGutterWidth, H: avail - 2}
	inset := a.replyInset(string(pageTasks), p)
	replyH := inset.Height(thread, replyBox.W, replyBox.H)
	for range replyH {
		lines = slices.Insert(lines, replyAt, hubLine{owner: -1})
		last++
	}
	scrollKey := fmt.Sprintf("hub:%s:%d", t.ID, a.ui.taskHubTab)
	start := a.ui.scrolls[scrollKey]
	if a.ui.taskHubIdx == 0 && first <= 2 {
		start = 0
	} else {
		if first < start {
			start = first
		}
		if last >= start+avail {
			start = min(first, last-avail+1)
		}
	}
	if replyH > 0 {
		start = max(start, last-avail+1)
	}
	start = max(0, min(start, max(0, len(lines)-avail)))
	a.saveScroll(scrollKey, start)

	rendered := 0
	for j := start; j < len(lines) && y < bottom; j++ {
		ln := lines[j]
		rendered++
		if j == replyAt && replyH > 0 {
			replyBox.Y = y
			inset.Draw(thread, replyBox)
		}
		bg := p.Bg
		focusedRow := active && ln.owner >= 0 && ln.owner == a.ui.taskHubIdx && a.ui.composingTask == ""
		if focusedRow {
			bg = p.FocusBg
			a.screen.FillRect(render.Rect{X: x - 1, Y: y, W: w + 1, H: 1}, ' ', p.Text, bg, 0)
			a.screen.DrawText(x-1, y, 1, "▌", p.Focus, bg, vt.AttrBold)
		}
		cx := x
		if ln.owner >= 0 {
			cx = a.drawStarGutter(cx, y, ln.starred, bg, p)
		}
		if ln.prefix != "" && cx < maxX {
			var pAttr vt.Attr
			if ln.prefixB {
				pAttr = vt.AttrBold
			}
			cx = a.screen.DrawTruncated(cx, y, maxX-cx, ln.prefix, ln.prefixCol, bg, pAttr)
		}
		if ln.text != "" && cx < maxX {
			tCol := ln.textCol
			if tCol.IsDefault() {
				tCol = p.Text
			}
			reserve := 0
			if ln.tag != "" {
				reserve += len([]rune(ln.tag)) + 2
			}
			tW := maxX - cx
			if reserve > 0 && tW-reserve >= 12 {
				tW -= reserve
			}
			cx = a.screen.DrawTruncated(cx, y, tW, ln.text, tCol, bg, ln.textAttr)
		}
		if ln.tag != "" && cx+2 < maxX {
			if ln.text != "" {
				cx += 2
			}
			cx = a.screen.DrawTruncated(cx, y, maxX-cx, ln.tag, ln.tagCol, bg, vt.AttrBold)
		}
		if ln.meta != "" && cx+2 < maxX {
			if ln.text != "" || ln.tag != "" {
				cx += 2
			}
			a.screen.DrawTruncated(cx, y, maxX-cx, ln.meta, p.Muted, bg, 0)
		}
		y++
	}
	if len(lines) > avail {
		a.drawScrollBadge(maxX, r.Y+1, start, rendered, len(lines), p, p.Bg)
	}
	if dotRows > 0 {
		a.screen.DrawHLine(x, dotsY-1, w, p.Border, p.Bg)
		a.drawInlineDots(x, dotsY, w, dotRows, t, p.Bg, p)
	}
}

func (a *App) drawHubComposer(r render.Rect, p render.Palette, t domain.Record) int {
	x, w := r.X+3, r.W-4
	if w < 6 || r.H < 3 {
		return r.Y + r.H
	}
	text := a.ui.hubDrafts[t.ID]
	cursor := len([]rune(text))
	composing := a.ui.composingTask != ""
	if composing {
		text = a.ui.taskHubBuf.String()
		cursor = a.ui.taskHubBuf.Cursor()
	}
	textW := max(4, w-3)
	lines, row, column := wrapComposerText(text, cursor, textW)
	maxLines := 4
	if r.H >= 24 {
		maxLines = 5
	}
	hasRule := r.H >= 6
	overhead := 2
	if hasRule {
		overhead = 3
	}
	height := min(maxLines, len(lines), max(1, r.H-overhead))
	y := r.Y + r.H - height - overhead
	top := y
	if hasRule {
		ruleCol := p.Border
		if composing {
			ruleCol = p.Focus
		}
		a.screen.DrawHLine(x, y, w, ruleCol, p.Bg)
		y++
	}
	a.screen.FillRect(render.Rect{X: x, Y: y, W: w, H: height + 2}, ' ', p.Text, p.Surface, 0)
	maxX := x + w
	var hx int
	if composing {
		hx = a.screen.DrawBadge(x, y, maxX, "INSERT · FOCUSED", p.Bg, p.Focus, true) + 1
		hint := "enter send · alt+enter newline · esc save draft"
		if len([]rune(text)) > 0 {
			hint = fmt.Sprintf("%d chars · %s", len([]rune(text)), hint)
		}
		a.screen.DrawTruncated(hx, y, max(0, maxX-hx), hint, p.Muted, p.Surface, 0)
	} else {
		hx = a.screen.DrawBadge(x, y, maxX, "NORMAL", p.Cyan, p.SurfaceHi, true) + 1
		hint := "m compose · W target"
		if len([]rune(text)) > 0 {
			hint = fmt.Sprintf("draft (%d chars) · %s", len([]rune(text)), hint)
		}
		a.screen.DrawTruncated(hx, y, max(0, maxX-hx), hint, p.Muted, p.Surface, 0)
	}
	start := max(0, row-height+1)
	if text == "" {
		a.screen.DrawTruncated(x, y+1, w, "> Type prompt for agent… (m compose, alt+enter newline)", p.Muted, p.Surface, vt.AttrItalic)
		if composing {
			a.screen.SetCursor(x+2, y+1, true)
		}
	} else {
		for i := 0; i < height; i++ {
			pref := "  "
			if start+i == 0 {
				pref = "> "
			}
			a.screen.DrawText(x, y+i+1, 2, pref, p.Cyan, p.Surface, vt.AttrBold)
			a.screen.DrawTruncated(x+2, y+i+1, max(0, w-2), lines[start+i], p.Text, p.Surface, 0)
		}
		if composing {
			a.screen.SetCursor(x+2+min(column, max(0, textW-1)), y+1+row-start, true)
		}
	}
	tgt := a.hubTarget(t)
	tgtCol := p.Cyan
	if strings.Contains(tgt, "(exited)") {
		tgtCol = p.Rose
	} else if strings.HasPrefix(tgt, "New ") {
		tgtCol = p.Amber
	}
	tx := a.screen.DrawText(x, r.Y+r.H-1, min(8, w), "Target: ", p.Muted, p.Surface, 0)
	a.screen.DrawTruncated(tx, r.Y+r.H-1, max(0, maxX-tx), tgt, tgtCol, p.Surface, vt.AttrBold)
	return top
}
