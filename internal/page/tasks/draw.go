package tasks

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if p.modal {
		p.drawModal(c, s)
	} else {
		p.drawFull(c, s)
	}
}

func (p *Page) drawFull(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	idx := p.index.of(s)
	all := allTasks(s)
	views := allTaskViews(all, idx, s, p.active.picker(s))
	activeView := p.activeViewIndex(views)
	modalOpen := !c.Live
	base := p.baseTasks(s)
	if modalOpen && !p.twoScreens(s) {
		base = all
	}
	fv := p.foldViewFor(base, modalOpen, s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	curIdx := p.at(len(tasks))
	split := p.canSplit(s)

	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	tx := c.Screen.DrawText(r.X+1, r.Y, min(7, r.W), "Tasks ", pal.Text, pal.Surface, vt.AttrBold) + 1
	maxX := r.X + r.W - 1
	for i, v := range views {
		if tx >= maxX {
			break
		}
		label := fmt.Sprintf("%s (%d)", v.label, p.countOnScreen(v.tasks, i, s))
		if i == activeView {
			badgeCol := pal.Accent
			if v.custom {
				if ccol := pal.SemanticColor(v.color); !ccol.IsDefault() && ccol != pal.Focus {
					badgeCol = ccol
				} else {
					badgeCol = pal.Pink
				}
			}
			tx = c.Screen.DrawBadge(tx, r.Y, maxX, "["+label+"]", pal.Bg, badgeCol, true) + 1
		} else {
			fg := pal.TextDim
			var attr vt.Attr
			if i == 2 && len(v.tasks) > 0 {
				fg = pal.Amber
				attr = vt.AttrBold
			} else if v.custom {
				if ccol := pal.SemanticColor(v.color); !ccol.IsDefault() && ccol != pal.Focus {
					fg = ccol
				} else {
					fg = pal.Pink
				}
			}
			tx = c.Screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), label, fg, pal.Surface, attr) + 2
		}
	}
	today := todayISO(s)
	todayCnt := p.countOnScreen(p.todayRowsFor(s, today, domain.TodayViewAssigned), activeView, s)
	if tx < maxX {
		startX := tx
		var endX int
		tLbl := fmt.Sprintf("☀ Today (%d)", todayCnt)
		if p.todayOnly {
			d := cmp.Or(p.todayDate, today)
			activeCnt := p.countOnScreen(p.todayRows(s, d), activeView, s)
			if d != today {
				tLbl = fmt.Sprintf("☀ %s (%d)", d, activeCnt)
			} else {
				tLbl = fmt.Sprintf("☀ Today (%d)", activeCnt)
			}
			endX = c.Screen.DrawBadge(tx, r.Y, maxX, "["+tLbl+"]", pal.Bg, pal.Amber, true)
			tx = endX + 1
		} else {
			endX = c.Screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), tLbl, pal.Amber, pal.Surface, 0)
			tx = endX + 2
		}
		if endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: r.Y, W: endX - startX, H: 1},
				Scope: "page",
				Kind:  "today_toggle",
				ID:    "today",
			})
		}
	}
	if sc, hasScope := page.ActiveScope(s); hasScope && !sc.IsEmpty() && tx+4 < maxX {
		scopeCol := pal.SemanticColor(cmp.Or(sc.Color, domain.DefaultScopeColor))
		if scopeCol == pal.Focus || scopeCol.IsDefault() {
			scopeCol = pal.Violet
		}
		chip := sc.Icon + " " + render.Truncate(sc.Title, 18)
		tx = c.Screen.DrawBadge(tx, r.Y, maxX, chip, pal.Bg, scopeCol, true) + 1
	}
	if tx+6 < maxX {
		hints := "· alt+v view · Y today · space fold · zM/zR all · E expand · m msg"
		if p.lanesLayout(s) {
			hints = "· enter drawer · space fold · zM/zR all · alt+v view · Y today · m msg"
		}
		if fv.onlyRoots() {
			hints = "· l open · ctrl+w l hub · alt+v view · Y today · m msg"
		} else if fv.isOpened() {
			hints = "· l unfold · h fold or back · backspace all tasks · ctrl+w l hub · alt+v view"
		}
		c.Screen.DrawTruncated(tx, r.Y, maxX-tx, hints, pal.Muted, pal.Surface, 0)
	}
	if p.showTodayTabs(r.H, s) {
		p.drawTodayTabsBar(c, r, s)
	}
	focused := p.focusedTask(tasks)
	fr := p.frameOf(r, focused, s)
	drawHub := func() {
		c.Screen.AddHit(render.HitZone{
			Rect:  fr.hub,
			Scope: "page",
			Kind:  "region",
			ID:    "hub",
		})
		if len(tasks) == 0 {
			p.drawHubEdge(c, fr.hub, pal.Border, s)
			c.Screen.DrawTruncated(fr.hub.X+3, fr.hub.Y+1, max(0, fr.hub.W-4), "Select or create a task to inspect its lanes, panes, artifacts and thread.", pal.Muted, pal.Bg, vt.AttrItalic)
		} else if p.useGroupedLanesHub(s) {
			p.drawLanesHub(c, fr.hub, focused, idx[focused.ID], s)
		} else {
			p.drawHub(c, fr.hub, focused, idx[focused.ID], s)
		}
	}
	// A hub beside the list is drawn first; a drawer goes over the list, so it comes last.
	if fr.hasHub && !fr.overlay {
		drawHub()
	}
	r = fr.list
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "tree",
	})
	if len(tasks) == 0 {
		msg := "No tasks yet. Press o or n to create your first task."
		if fv.onlyRoots() && !p.todayOnly && s.Search() == "" && p.countOnScreen(views[doneViewIndex].tasks, doneViewIndex, s) > 0 && activeView == 0 {
			msg = "No open tasks — alt+v shows the done ones · o adds one"
		} else if p.todayOnly {
			if todayViewsEnabled(s) {
				msg = "No tasks in Today · " + todayViewLabel(p.activeTodayView(s)) + " — alt+y switch · Y exit today"
			} else {
				msg = "No tasks in Today — Y exit today"
			}
		} else if activeView != 0 || s.Search() != "" || len(all) > 0 {
			msg = "No tasks in " + views[activeView].label + " view — alt+v switch · esc clear"
		}
		c.Screen.DrawTruncated(r.X+1, r.Y, r.W-2, msg, pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		if fr.header {
			p.drawLanesHeader(c, r, fv, folding, s)
		}
		p.drawTaskOutline(c, r, tasks, curIdx, idx, fv, folding, split, modalOpen, s)
		if fv.isOpened() && len(p.forest.of(s).under(fv.openedID(), base)) == 0 && len(tasks) == 1 {
			_, total, _ := p.measureOutline(r, tasks, curIdx, idx, fv, folding, split, modalOpen, s)
			p.drawEmptyList(c, r, r.Y+total+1, views[activeView].label, s)
		}
		if fr.dots.H > 0 {
			drawInlineDots(c.Screen, fr.dots.X+2, fr.dots.Y, fr.dots.W-3, fr.dots.H, focused, pal.Bg, pal, s)
		}
	}
	if fr.hasHub && fr.overlay {
		c.Screen.CoverRecords(fr.hub)
		drawHub()
	}
	if fr.dock.H > 0 {
		p.drawActivePanesDock(c, fr.dock, s)
	}
}

// hasTodayMark says whether the row of t has a Today marker before its title: its own day,
// the day of a parent, or the placeholder of the Today filter. Every row layout asks here.
func (p *Page) hasTodayMark(t domain.Record, fv taskFoldView) bool {
	return t.StringProp("todayDate") != "" || p.todayOnly || fv.todayByParent(t.ID)
}

// markFollows says whether the Today marker of t goes behind its title, so that the titles of
// the root tasks and of an opened task all start at one edge.
func (p *Page) markFollows(t domain.Record, fv taskFoldView) bool {
	return (fv.onlyRoots() || fv.isOpened()) && !p.todayOnly && p.hasTodayMark(t, fv)
}

type outlineBadge struct {
	text           string
	col            vt.Color
	bold           bool
	indicatorKey   string
	indicatorLabel string
	glyph          string
	colorTok       string
	meaning        string
}

type outlineLayout struct {
	kind         outlineNodeKind
	foldX        int
	glyphX       int
	markerW      int
	textX        int
	textW        int
	right        int
	hasTags      bool
	markAfter    bool // the Today marker stands behind the title
	badges       []outlineBadge
	badgeW       int
	lines        []string
	noteLines    []string
	noteOverflow bool
	truncate     bool
	overflowLine bool
	curRow       int
	curCol       int
}

func (p *Page) rowGutterBadges(t domain.Record, selected bool, pal render.Palette, s page.Snapshot) ([]outlineBadge, int) {
	var badges []outlineBadge
	badgeW := 0
	if tasksCommentGutterEnabled(s) {
		cs := p.index.commentSummary(t.ID)
		if txt, glyph, tok, fg, attr, ok := commentGutterBadge(cs, s, pal); ok {
			key := "tasks.gutter.comments.read"
			if cs.hasUnread {
				key = "tasks.gutter.comments.unread"
			}
			badges = append(badges, outlineBadge{
				text:           txt,
				col:            fg,
				bold:           attr&vt.AttrBold != 0,
				indicatorKey:   key,
				indicatorLabel: "Task comments",
				glyph:          glyph,
				colorTok:       tok,
				meaning:        commentSummaryMeaning(cs),
			})
			badgeW += len([]rune(txt)) + 1
		}
	}
	if tasksNotesGutterEnabled(s) && hasTaskNotes(t) {
		exp := p.notesInlineExpanded(t.ID, s)
		fg, tok, attr := notesGutterStyle(exp, selected, pal)
		badges = append(badges, outlineBadge{
			text:           notesGutterGlyph,
			col:            fg,
			bold:           attr&vt.AttrBold != 0,
			indicatorKey:   "tasks.gutter.notes",
			indicatorLabel: "Task notes",
			glyph:          notesGutterGlyph,
			colorTok:       tok,
			meaning:        "Task has notes (z n toggle inline; shown in Task Hub overview)",
		})
		badgeW += len([]rune(notesGutterGlyph)) + 1
	}
	return badges, badgeW
}

func (p *Page) layoutOutlineRow(r render.Rect, pal render.Palette, t domain.Record, g hubGroups, fv taskFoldView, outline, folding, selected, editing, detailRight, wrap bool, maxLines int, cols *lanesColumns, visualLines bool, pills refpill.Set, s page.Snapshot) outlineLayout {
	if cols != nil {
		return p.layoutLanesRow(r, pal, *cols, t, fv, folding, selected, editing, visualLines, pills, s)
	}
	depth := taskDepth(t, fv)
	kind := nodeKindFor(depth, fv.hasChildren(t.ID), outline)
	indent := outlineIndent(fv.shownDepth(depth, kind), kind, false, max(0, r.W-42))
	foldW := fv.foldWidth(folding)
	foldX := r.X + 1 + render.StarGutterWidth + indent
	glyphX := foldX + foldW
	markerW := outlineMarkerWidth(kind)
	textX := glyphX + markerW
	markAfter := p.markFollows(t, fv)
	if !markAfter && p.hasTodayMark(t, fv) {
		textX += 2
	}
	end := r.X + r.W - 1
	if editing {
		textW := max(1, end-textX)
		p.b.setEditWrap(textW, visualLines)
		caret, _ := p.b.editCaret()
		lines, curRow, curCol := render.WrapCells(p.b.editText(), caret, textW)
		return outlineLayout{
			kind:    kind,
			foldX:   foldX,
			glyphX:  glyphX,
			markerW: markerW,
			textX:   textX,
			textW:   textW,
			right:   end,
			lines:   lines,
			curRow:  curRow,
			curCol:  curCol,
		}
	}
	right := end
	if r.W >= 66 {
		right -= 12
	}
	var badges []outlineBadge
	badgeW := 0
	if fv.onlyRoots() {
		lbl, col := p.rootCount(t, fv, pal)
		lbl = fmt.Sprintf("%*s", lanesDoneW, lbl) // the same width on every row
		badges = append(badges, outlineBadge{text: lbl, col: col})
		badgeW += lanesDoneW + 1
	}
	if folding && p.b.isCollapsed(t.ID) {
		if hidden := fv.descendantCount(t.ID); hidden > 0 {
			lbl := fmt.Sprintf("(+%d)", hidden)
			badges = append(badges, outlineBadge{text: lbl, col: pal.Cyan, bold: true})
			badgeW += len([]rune(lbl)) + 1
		}
	}
	if gb, gw := p.rowGutterBadges(t, selected, pal, s); gw > 0 {
		badges = append(badges, gb...)
		badgeW += gw
	}
	if r.W >= 43 {
		open := 0
		for _, rec := range g[2] {
			if domain.NeedsAnswer(rec) {
				open++
			}
		}
		specs := []struct {
			n    int
			sym  string
			col  vt.Color
			bold bool
		}{
			{len(g[1]), "▸", pal.Cyan, false},
			{len(g[0]), "⟳", pal.Blue, false},
			{len(g[2]), "▤", pal.Emerald, false},
			{len(g[3]), "≡", pal.TextDim, false},
			{open, "?", pal.Amber, true},
		}
		for _, sp := range specs {
			if sp.n > 0 {
				lbl := fmt.Sprintf("%s%d", sp.sym, sp.n)
				badges = append(badges, outlineBadge{text: lbl, col: sp.col, bold: sp.bold})
				badgeW += len([]rune(lbl)) + 1
			}
		}
	}
	if badgeW > 0 && right-badgeW-4 > textX+8 {
		right -= badgeW
	} else {
		badges = nil
		badgeW = 0
	}
	right -= 4
	textW := max(1, right-textX)
	hasTags := len(t.Tags()) > 0 && textW > 33
	if hasTags {
		textW -= 16
	}
	if markAfter {
		textW = max(1, textW-2)
	}
	if fv.onlyRoots() { // one quiet line for each root task: its whole text is in the hub
		wrap, selected, detailRight = false, false, true
	}
	lines, truncate, overflowLine := outlineDisplayLines(t, pills, textW, selected, detailRight, wrap, maxLines)
	var noteLines []string
	var noteOverflow bool
	if hasTaskNotes(t) && p.notesInlineExpanded(t.ID, s) {
		noteLines, noteOverflow = inlineNoteLines(t, textW, defaultInlineNotesLines)
	}
	return outlineLayout{
		kind:         kind,
		foldX:        foldX,
		glyphX:       glyphX,
		markerW:      markerW,
		textX:        textX,
		textW:        textW,
		right:        right,
		hasTags:      hasTags,
		markAfter:    markAfter,
		badges:       badges,
		badgeW:       badgeW,
		lines:        lines,
		noteLines:    noteLines,
		noteOverflow: noteOverflow,
		truncate:     truncate,
		overflowLine: overflowLine,
	}
}

func (p *Page) measureOutline(r render.Rect, tasks []domain.Record, curIdx int, idx map[string]hubGroups, fv taskFoldView, folding, split, modalOpen bool, s page.Snapshot) ([]outlineSpan, int, int) {
	outline := isOutlineLayout(s) && !fv.onlyRoots()
	rootSpacing := tasksRootSpacing(s, false, outline)
	detailRight := tasksDetailRight(s, split)
	wrap := tasksWrapEnabled(s)
	maxLines := tasksExpandMaxLines(s)
	laneStripOn := s.Flag("ui.tasks_lane_strip", true)
	cmdMode := tasksCmdStripMode(s)
	visualLines := readlineVisualLines(s)
	cols := p.lanesColumnsOrNil(r, s)
	pills := refpill.For(s)
	caretRow := 0
	spans, total := computeOutlineSpans(
		len(tasks),
		func(i int) int {
			if fv.isDoneDividerBefore(i) {
				return doneDividerLines
			}
			if fv.onlyRoots() || fv.isOpened() && (cols != nil || !outline) {
				if screenGapBefore(tasks, fv, i) {
					return 1
				}
				return 0
			}
			if cols != nil {
				if lanesGapBefore(tasks, fv, i) {
					return 1
				}
				return 0
			}
			if outlineGapBefore(tasks, fv, outline, rootSpacing, i) {
				return 1
			}
			return 0
		},
		func(i int) int {
			t := tasks[i]
			selected := i == curIdx && !modalOpen
			editing := p.b.editingTask(t.ID) && !modalOpen
			lay := p.layoutOutlineRow(r, render.Palette{}, t, idx[t.ID], fv, outline, folding, selected, editing, detailRight, wrap, maxLines, cols, visualLines, pills, s)
			if editing {
				caretRow = lay.curRow
			}
			rh := max(1, len(lay.lines)) + len(lay.noteLines)
			if cols != nil || fv.onlyRoots() { // one line per task, plus its notes when they are open
				return rh
			}
			hasSubLine := false
			if laneStripOn {
				if _, hasStrip := p.index.laneStripPreloaded(t, s); hasStrip {
					hasSubLine = true
				}
			}
			if !hasSubLine && hasCmdStripSubLine(p.index.cmdStrip(t.ID), cmdMode, selected) {
				hasSubLine = true
			}
			if hasSubLine {
				rh++
			}
			if !split && selected {
				rh += inlineDotRows(t, s)
			}
			return rh
		},
	)
	return spans, total, caretRow
}

func (p *Page) drawTaskOutline(c page.Canvas, r render.Rect, tasks []domain.Record, curIdx int, idx map[string]hubGroups, fv taskFoldView, folding, split, modalOpen bool, s page.Snapshot) {
	pal := c.Palette
	today := todayISO(s)
	outline := isOutlineLayout(s) && !fv.onlyRoots()
	detailRight := tasksDetailRight(s, split)
	wrap := tasksWrapEnabled(s)
	maxLines := tasksExpandMaxLines(s)
	spans, _, caretRow := p.measureOutline(r, tasks, curIdx, idx, fv, folding, split, modalOpen, s)

	winTop := p.oScroll.topLine()
	if curIdx >= 0 && curIdx < len(tasks) && p.b.editingTask(tasks[curIdx].ID) && !modalOpen {
		caretLine := spans[curIdx].start + caretRow
		if caretLine < winTop {
			winTop = caretLine
		} else if caretLine >= winTop+r.H {
			winTop = caretLine - r.H + 1
		}
	}
	var sticky []int
	if tasksStickyAncestors(s) && !modalOpen {
		sticky = computeStickyAncestors(tasks, spans, fv, curIdx, winTop, r.H)
	}
	contentTop := winTop + len(sticky)
	winEnd := winTop + r.H
	firstRow := -1
	rendered := 0
	end := r.X + r.W - 1
	cols := p.lanesColumnsOrNil(r, s)
	gutterX := r.X + 1
	if cols != nil {
		outline, gutterX = false, cols.gutterX
	}
	laneStripOn := cols == nil && !fv.onlyRoots() && s.Flag("ui.tasks_lane_strip", true)
	cmdMode := tasksCmdStripMode(s)
	taskIcon, taskColorName := s.Style("task")
	gutterStyled := tasksGutterStylingEnabled(s)
	doneStrike := tasksDoneStrikethroughEnabled(s)
	focusPlainTitle := tasksFocusPlainTitleEnabled(s)
	keepSpacers := tasksKeepSpacersEnabled(s)
	visualLines := readlineVisualLines(s)
	pills := refpill.For(s)
	leftMatcher := tasksLeftMatcher(s)
	leftHighlight := !leftMatcher.IsEmpty() && s.Flag("ui.filter_highlight", true)
	for si, ancIdx := range sticky {
		drawStickyRow(c.Screen, r.X, gutterX, r.Y+si, r.W-1, max(0, r.W-42), cols != nil, outline, folding, tasks[ancIdx], fv, taskIcon, taskColorName, pal.Surface, pal)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: r.Y + si, W: r.W, H: 1},
			Scope: "page",
			Kind:  "task_row",
			ID:    tasks[ancIdx].ID,
			Index: ancIdx,
		})
	}
	if splitIdx := fv.doneSplitIndex(); splitIdx > 0 && splitIdx < len(spans) {
		divVY := spans[splitIdx].start - doneDividerRowOffset
		if divVY >= contentTop && divVY < winEnd {
			ry := r.Y + (divVY - winTop)
			drawDoneSectionDivider(c.Screen, gutterX, ry, max(0, end-gutterX), fv.doneCount(), pal.Bg, pal)
		}
	}
	for i, t := range tasks {
		sp := spans[i]
		if sp.end <= contentTop {
			continue
		}
		if sp.start >= winEnd {
			break
		}
		if firstRow < 0 {
			firstRow = i
		}
		rendered++
		bg := pal.Bg
		selected := i == curIdx && !modalOpen
		editing := p.b.editingTask(t.ID) && !modalOpen
		if selected {
			bg = pal.SurfaceHi
			if !p.hubFocus && !p.dockFocus {
				bg = pal.FocusBg
			}
		}
		lay := p.layoutOutlineRow(r, pal, t, idx[t.ID], fv, outline, folding, selected, editing, detailRight, wrap, maxLines, cols, visualLines, pills, s)
		var mark page.ProjectMark
		if cols != nil {
			mark = projectMarkOf(t, s)
		}

		status := t.StringProp("status")
		priority := t.StringProp("priority")
		starred := t.BoolProp("starred")
		unstyled := isTaskUnstyled(t)
		blankSpacer := !editing && keepSpacers && isBlankSpacerTask(t)
		runningGrad := !editing && !blankSpacer && tasksRunningGradientEnabled(s) && p.index.hasRunningPane(t.ID)
		var gStyle taskGutterStyle
		var glyph string
		var col, titleFG vt.Color
		var glyphAttr, titleAttr vt.Attr
		if gutterStyled {
			gStyle = resolveTaskGutterStyle(lay.kind, status, priority, starred, selected, taskIcon, taskColorName, pal)
			glyph, col, glyphAttr, titleFG, titleAttr = gStyle.marker, gStyle.markerFG, gStyle.markerAttr, gStyle.titleFG, gStyle.titleAttr
		} else {
			glyph, col, glyphAttr, titleFG, titleAttr = outlineNodeColors(lay.kind, status, starred, selected, taskIcon, taskColorName, pal)
		}
		if cols != nil && glyph == taskIcon { // a task still to do is an open circle, as in the Lanes list
			glyph, col, glyphAttr = "○", pal.TextDim, 0
		}
		if doneStrike && strings.EqualFold(strings.TrimSpace(status), "done") {
			titleFG, titleAttr = applyDoneTaskStyle(status, true, titleFG, titleAttr, pal)
			col = nonFocusGutterColor(col, pal)
			glyphAttr &^= vt.AttrDim
		}
		titleFG, titleAttr = resolveTaskTitleStyle(unstyled, selected, editing, focusPlainTitle, titleFG, titleAttr, pal)
		if fv.isHeading(t.ID) {
			titleAttr |= vt.AttrBold
		}

		for li := range lay.lines {
			vy := sp.start + li
			if vy < contentTop || vy >= winEnd {
				continue
			}
			ry := r.Y + (vy - winTop)
			focusedInOutliner := selected && !p.hubFocus && !p.dockFocus
			if selected {
				if focusedInOutliner {
					c.Screen.DrawText(r.X, ry, 1, "▌", pal.Focus, bg, vt.AttrBold)
				}
				c.Screen.FillRect(render.Rect{X: r.X + 1, Y: ry, W: r.W - 2, H: 1}, ' ', pal.Text, bg, 0)
			}
			if cols != nil {
				if !focusedInOutliner && gutterStyled && !blankSpacer && gStyle.barRune != 0 {
					c.Screen.DrawText(r.X, ry, 1, string(gStyle.barRune), gStyle.barFG, bg, gStyle.barAttr)
				}
				drawProjectStrip(c.Screen, r.X+1, ry, mark, bg)
			} else if !focusedInOutliner && gutterStyled && !blankSpacer && gStyle.barRune != 0 {
				if li == 0 {
					c.Screen.DrawText(r.X, ry, 1, string(gStyle.barRune), gStyle.barFG, bg, gStyle.barAttr)
				} else {
					c.Screen.DrawText(r.X, ry, 1, "▏", gStyle.barFG, bg, vt.AttrDim)
				}
			}
			c.Screen.DrawStarGutter(gutterX, ry, starred && li == 0, bg, pal)
			if blankSpacer {
				if li == 0 && folding && fv.hasTree() && fv.hasChildren(t.ID) {
					if p.b.isCollapsed(t.ID) {
						c.Screen.DrawText(lay.foldX, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(lay.foldX, ry, 2, "▾", pal.Muted, bg, 0)
					}
				}
				continue
			}
			if li == 0 {
				c.Screen.MarkRecord(t, render.Rect{X: r.X + 1, Y: ry, W: r.W - 2, H: 1})
				if fv.isHeading(t.ID) {
					c.Screen.DrawText(lay.foldX, ry, 2, "‹", pal.Cyan, bg, vt.AttrBold)
				} else if folding && fv.hasTree() && fv.hasChildren(t.ID) {
					if p.b.isCollapsed(t.ID) {
						c.Screen.DrawText(lay.foldX, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(lay.foldX, ry, 2, "▾", pal.Muted, bg, 0)
					}
				}
				c.Screen.DrawText(lay.glyphX, ry, lay.markerW, glyph, col, bg, glyphAttr)
				markX := lay.glyphX + lay.markerW
				if lay.markAfter {
					markX = lay.textX + min(lay.textW, runewidth.StringWidth(lay.lines[0])) + 1
				}
				if td := t.StringProp("todayDate"); editing && p.markFollows(t, fv) {
					// nothing: the caret is at the end of the title
				} else if fv.todayByParent(t.ID) {
					c.Screen.DrawText(markX, ry, 2, "☀", pal.Muted, bg, 0)
				} else if td != "" {
					if td == today {
						c.Screen.DrawText(markX, ry, 2, "☀", pal.Amber, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(markX, ry, 2, "◌", pal.Muted, bg, 0)
					}
				} else if p.todayOnly {
					c.Screen.DrawText(markX, ry, 2, "◌", pal.Muted, bg, 0)
				}
				if !editing && cols != nil {
					if lay.badgeW > 0 {
						bx := cols.textEnd - lay.badgeW + 1
						drawOutlineBadges(c.Screen, bx, ry, render.Rect{X: r.X, Y: ry, W: r.W, H: 1}, t, lay.badges, bg)
					}
					p.drawLanesCells(c, *cols, ry, t, mark, fv, bg, s)
				} else if !editing {
					rx := end
					if r.W >= 66 {
						rx -= 12
						c.Screen.DrawTruncated(rx+1, ry, 11, status, pal.SemanticColor(status), bg, 0)
					}
					if lay.badgeW > 0 {
						rx -= lay.badgeW
						drawOutlineBadges(c.Screen, rx+1, ry, render.Rect{X: r.X, Y: ry, W: r.W, H: 1}, t, lay.badges, bg)
					}
					rx -= 4
					c.Screen.DrawText(rx+1, ry, 3, t.StringProp("priority"), pal.SemanticColor(t.StringProp("priority")), bg, vt.AttrBold)
					if lay.hasTags {
						drawTagChips(c.Screen, lay.right-15, ry, lay.right-1, t.Tags(), pal, s)
					}
				}
			}
			if editing {
				c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], pal.Emerald, bg, vt.AttrBold)
				if li == lay.curRow {
					c.Screen.SetCursor(lay.textX+min(lay.curCol, max(lay.textW-1, 0)), ry, true)
				}
			} else if lay.overflowLine && li == len(lay.lines)-1 {
				c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], pal.Muted, bg, vt.AttrItalic)
			} else if refpill.Has(lay.lines[li]) {
				look := refpill.Look{FG: titleFG, BG: bg, Attrs: titleAttr, Live: selected, Cut: lay.truncate, Scope: "page"}
				if runningGrad {
					look.Plain = p.gradient.painter(c.Screen, bg, titleAttr, pal)
				}
				pills.Draw(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], look, pal)
			} else if leftHighlight {
				spans := leftMatcher.Spans(lay.lines[li])
				if len(spans) > 0 {
					searchbox.DrawHighlighted(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr, spans, pal, true)
				} else if runningGrad {
					drawGradientText(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], bg, titleAttr, p.gradient.frameIndex(), lay.truncate, pal)
				} else if lay.truncate {
					c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
				} else {
					c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
				}
			} else if runningGrad {
				drawGradientText(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], bg, titleAttr, p.gradient.frameIndex(), lay.truncate, pal)
			} else if lay.truncate {
				c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
			} else {
				c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
			}
		}
		nextVY := sp.start + len(lay.lines)
		for ni, nl := range lay.noteLines {
			vy := nextVY + ni
			if vy >= contentTop && vy < winEnd {
				ry := r.Y + (vy - winTop)
				if selected {
					if !p.hubFocus && !p.dockFocus {
						c.Screen.DrawText(r.X, ry, 1, "▌", pal.Focus, bg, vt.AttrBold)
					}
					c.Screen.FillRect(render.Rect{X: r.X + 1, Y: ry, W: r.W - 2, H: 1}, ' ', pal.Text, bg, 0)
				}
				if cols != nil {
					drawProjectStrip(c.Screen, r.X+1, ry, mark, bg)
				}
				drawInlineNoteLine(c.Screen, lay.textX, ry, max(0, end-lay.textX), nl, ni == 0, lay.noteOverflow && ni == len(lay.noteLines)-1, bg, pal)
			}
		}
		nextVY += len(lay.noteLines)
		hasLane := false
		var strip view.Bound
		if laneStripOn {
			strip, hasLane = p.index.laneStripPreloaded(t, s)
		}
		cmdData := p.index.cmdStrip(t.ID)
		hasCmd := cols == nil && !fv.onlyRoots() && hasCmdStripSubLine(cmdData, cmdMode, selected)
		if hasLane || hasCmd {
			if nextVY >= contentTop && nextVY < winEnd {
				subY := r.Y + (nextVY - winTop)
				subX := lay.textX
				if hasLane {
					strip.DrawInline(c.Screen, subX, subY, max(0, end-subX), pal, pal.Bg)
					if hasCmd {
						if afterX := inlineRowEndX(c.Screen, subX, end, subY); afterX > subX {
							subX = afterX + 2
						}
					}
				}
				if hasCmd && subX < end {
					drawCmdStrip(c.Screen, subX, subY, end, render.Rect{X: r.X, Y: subY, W: r.W, H: 1}, t, cmdData, cmdMode, selected, pal)
				}
			}
			nextVY++
		}
		if !split && selected && cols == nil && !fv.onlyRoots() {
			if dotRows := inlineDotRows(t, s); dotRows > 0 && nextVY >= contentTop && nextVY+dotRows <= winEnd {
				drawInlineDots(c.Screen, r.X+2, r.Y+(nextVY-winTop), r.W-3, dotRows, t, pal.Bg, pal, s)
			}
		}
		if visStart, visEnd := max(sp.start, contentTop), min(sp.end, winEnd); visStart < visEnd {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: r.X, Y: r.Y + (visStart - winTop), W: r.W, H: visEnd - visStart},
				Scope: "page",
				Kind:  "task_row",
				ID:    t.ID,
				Index: i,
			})
			if fv.isHeading(t.ID) {
				c.Screen.AddHit(render.HitZone{
					Rect:  render.Rect{X: r.X, Y: r.Y + (visStart - winTop), W: max(0, lay.glyphX-r.X), H: 1},
					Scope: "page",
					Kind:  "all_tasks",
					ID:    t.ID,
				})
			}
		}
	}
	badgeY := r.Y - 1
	if cols != nil { // the row above the list names the columns
		badgeY--
	}
	if r.W >= 86 {
		c.Screen.DrawScrollBadge(end, badgeY, max(0, firstRow), rendered, len(tasks), pal, pal.Surface)
	}
}

// tasksDoneStrikethroughEnabled reports whether done tasks render with subtle
// italic + strikethrough styling instead of dimmed text (opt-out via
// `ui.tasks_done_strikethrough`).
func tasksDoneStrikethroughEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_done_strikethrough", true)
}

// tasksFocusPlainTitleEnabled reports whether the focused task's title/body text
// temporarily reverts to plain, easy-to-read text while the rest of the row
// retains its status and theme styling (opt-out via `ui.tasks_focus_plain_title`).
func tasksFocusPlainTitleEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_focus_plain_title", true)
}

// isTaskUnstyled reports whether t explicitly opts out of done/status text styling.
func isTaskUnstyled(t domain.Record) bool {
	return t.BoolProp("unstyled")
}

// resolveTaskTitleStyle applies unstyled-task and focused-plain-title overrides
// to the task title/body text only, leaving row chrome, glyphs, and badges intact.
func resolveTaskTitleStyle(unstyled, selected, editing, focusPlain bool, titleFG vt.Color, titleAttr vt.Attr, pal render.Palette) (vt.Color, vt.Attr) {
	if unstyled || (selected && !editing && focusPlain) {
		return nonFocusGutterColor(pal.Text, pal), 0
	}
	return titleFG, titleAttr
}

// applyDoneTaskStyle applies readable muted italic + strikethrough styling to
// done task text without harsh AttrDim, keeping pal.Focus and project colors untouched.
func applyDoneTaskStyle(status string, strikeOn bool, titleFG vt.Color, titleAttr vt.Attr, pal render.Palette) (vt.Color, vt.Attr) {
	if !strikeOn || !strings.EqualFold(strings.TrimSpace(status), "done") {
		return titleFG, titleAttr
	}
	return nonFocusGutterColor(pal.Muted, pal), (titleAttr &^ (vt.AttrDim | vt.AttrBold)) | vt.AttrItalic | vt.AttrStrike
}

func tagColor(tagName string, pal render.Palette, s page.Snapshot) vt.Color {
	want := strings.ToLower(domain.NormalizeTagName(tagName))
	for tg := range s.Records("tag") {
		if strings.ToLower(tg.StringProp("name")) == want {
			return pal.SemanticColor(cmp.Or(tg.StringProp("color"), "pink"))
		}
	}
	return pal.Pink
}

func drawTagChips(scr *render.Screen, x, y, maxX int, tags []string, pal render.Palette, s page.Snapshot) {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		x = scr.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, tagColor(tg, pal, s), true) + 1
	}
}

func drawOutlineBadges(scr *render.Screen, bx, ry int, ownerRect render.Rect, t domain.Record, badges []outlineBadge, bg vt.Color) {
	for _, b := range badges {
		var attr vt.Attr
		if b.bold {
			attr = vt.AttrBold
		}
		startX := bx
		w := len([]rune(b.text))
		endX := scr.DrawText(bx, ry, w, b.text, b.col, bg, attr)
		if b.indicatorKey != "" && endX > startX {
			scr.RecordIndicator(render.RenderedIndicator{
				Key:        b.indicatorKey,
				Label:      b.indicatorLabel,
				Glyph:      b.glyph,
				ColorToken: b.colorTok,
				Category:   "gutter",
				Meaning:    b.meaning,
				BadgeRect:  render.Rect{X: startX, Y: ry, W: endX - startX, H: 1},
				OwnerRect:  ownerRect,
				OwnerRef:   t.Ref(),
				OwnerLabel: t.Title(),
			})
		}
		bx = endX + 1
	}
}

func inlineDotRows(rec domain.Record, s page.Snapshot) int {
	return page.DotRows(rec, s)
}

func drawInlineDots(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) {
	page.DrawInlineDots(scr, x, y, w, rows, rec, bg, pal, s)
}
