package tasks

import (
	"cmp"
	"fmt"
	"strconv"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	defaultTasksModalWidthPct  = 86
	defaultTasksModalHeightPct = 86
	minTasksModalPct           = 50
	maxTasksModalPct           = 95
)

func tasksModalWidthPct(s page.Snapshot) int {
	return tasksModalPct(s, "ui.tasks_modal_width_pct", defaultTasksModalWidthPct)
}

func tasksModalHeightPct(s page.Snapshot) int {
	return tasksModalPct(s, "ui.tasks_modal_height_pct", defaultTasksModalHeightPct)
}

func tasksModalPct(s page.Snapshot, id string, fallback int) int {
	if s == nil {
		return fallback
	}
	raw := settingText(s, id)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return max(minTasksModalPct, min(maxTasksModalPct, n))
}

// ModalBox computes the roomier centered frame for the Tasks modal (~86% width × ~86% height,
// configurable via ui.tasks_modal_width_pct and ui.tasks_modal_height_pct, clamped to [50, 95]
// and bounded cleanly for small terminals).
func ModalBox(body render.Rect, s page.Snapshot) render.Rect {
	wPct := tasksModalWidthPct(s)
	hPct := tasksModalHeightPct(s)
	maxW := max(1, body.W-2)
	maxH := max(1, body.H-2)
	if body.W <= 4 {
		maxW = max(1, body.W)
	}
	if body.H <= 4 {
		maxH = max(1, body.H)
	}
	w := min(maxW, max(body.W*wPct/100, min(68, maxW)))
	h := min(maxH, max(body.H*hPct/100, min(20, maxH)))
	return render.Rect{
		X: body.X + (body.W-w)/2,
		Y: body.Y + (body.H-h)/2,
		W: w,
		H: h,
	}
}

func modalExpandMaxLines(s page.Snapshot, listAvail int) int {
	if s != nil && settingText(s, "ui.tasks_expand_max_lines") != "" {
		return tasksExpandMaxLines(s)
	}
	return max(defaultExpandMaxLines, listAvail/2)
}

type modalRowLayout struct {
	kind         outlineNodeKind
	lines        []string
	noteLines    []string
	noteOverflow bool
	curRow       int
	curCol       int
	indent       int
	markerW      int
	textX        int
	textW        int
	showPrio     bool
	showStatus   bool
	foldBadge    string
	badges       []outlineBadge
	badgeW       int
	truncate     bool
	overflowLine bool
}

func (p *Page) settleModal(w, h int, s page.Snapshot) {
	p.index.of(s)
	fv := p.foldView(s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	p.gradient.step(s.Now(), tasksRunningGradientEnabled(s), tasksGradientSpeed(s), p.index.anyRunningPane(tasks))
	if len(tasks) == 0 {
		p.b.selectAt(0, 0)
		p.oScroll.reset()
		return
	}
	curIdx := p.b.at(len(tasks))
	p.b.selectAt(curIdx, len(tasks))
	iw := max(12, w-4)
	listAvail := max(1, h-5)
	spans, total, caretRow := p.measureModal(iw, listAvail, tasks, curIdx, fv, folding, s)
	cur := tasks[curIdx]
	reserve, pinned := stickyCallbacks(tasks, spans, fv, curIdx, listAvail, tasksStickyAncestors(s))
	p.oScroll.settle(spans, total, curIdx, cur.ID, listAvail, iw, p.b.editingTask(cur.ID), caretRow, reserve, pinned)
}

func (p *Page) measureModal(iw, listAvail int, tasks []domain.Record, curIdx int, fv taskFoldView, folding bool, s page.Snapshot) ([]outlineSpan, int, int) {
	outline := isOutlineLayout(s)
	rootSpacing := tasksRootSpacing(s, true, outline)
	foldW := 0
	if folding && fv.hasTree() {
		foldW = 2
	}
	wrap := tasksWrapEnabled(s)
	maxLines := modalExpandMaxLines(s, listAvail)
	visualLines := readlineVisualLines(s)
	pills := refpill.For(s)
	caretRow := 0
	spans, total := computeOutlineSpans(
		len(tasks),
		func(i int) int {
			if fv.isDoneDividerBefore(i) {
				return doneDividerLines
			}
			if outlineGapBefore(tasks, fv, outline, rootSpacing, i) {
				return 1
			}
			return 0
		},
		func(i int) int {
			tk := tasks[i]
			hidden := 0
			if folding && p.b.isCollapsed(tk.ID) {
				hidden = fv.descendantCount(tk.ID)
			}
			editing := p.b.editingTask(tk.ID)
			lay := p.layoutModalRow(2, iw, render.Palette{}, tk, fv, outline, foldW, hidden, i == curIdx, editing, wrap, maxLines, visualLines, pills, s)
			if editing {
				caretRow = lay.curRow
			}
			return max(1, len(lay.lines)) + len(lay.noteLines)
		},
	)
	return spans, total, caretRow
}

func taskModalLayout(x, iw int, tk domain.Record, fv taskFoldView, outline bool, foldW, hiddenKids int, editing bool) (kind outlineNodeKind, indent, markerW, textX, textW int, showPrio, showStatus bool, foldBadge string) {
	depth := taskDepth(tk, fv)
	kind = nodeKindFor(depth, fv.hasChildren(tk.ID), outline)
	indent = outlineIndent(depth, kind, true, max(0, iw-22))
	markerW = outlineMarkerWidth(kind)
	textX = x + render.StarGutterWidth + indent + foldW + markerW
	if (tk.StringProp("todayDate") != "" || fv.todayByParent(tk.ID)) && iw-indent > 14 {
		textX += 2
	}
	right := x + iw
	if !editing {
		if iw >= 56 {
			showStatus = true
			right -= 12
		}
		if iw >= 36 {
			showPrio = true
			right -= 4
		}
		if hiddenKids > 0 {
			lbl := fmt.Sprintf("(+%d)", hiddenKids)
			if right-(len(lbl)+1) > textX+8 {
				foldBadge = lbl
				right -= len(lbl) + 1
			}
		}
	}
	textW = max(8, right-textX)
	return kind, indent, markerW, textX, textW, showPrio, showStatus, foldBadge
}

func (p *Page) layoutModalRow(x, iw int, pal render.Palette, tk domain.Record, fv taskFoldView, outline bool, foldW, hiddenKids int, selected, editing, wrap bool, maxLines int, visualLines bool, pills refpill.Set, s page.Snapshot) modalRowLayout {
	kind, indent, markerW, textX, textW, showPrio, showStatus, foldBadge := taskModalLayout(x, iw, tk, fv, outline, foldW, hiddenKids, editing)
	if editing {
		p.b.setEditWrap(textW, visualLines)
		caret, _ := p.b.editCaret()
		lines, curRow, curCol := render.WrapCells(p.b.editText(), caret, textW)
		return modalRowLayout{
			kind:       kind,
			lines:      lines,
			curRow:     curRow,
			curCol:     curCol,
			indent:     indent,
			markerW:    markerW,
			textX:      textX,
			textW:      textW,
			showPrio:   showPrio,
			showStatus: showStatus,
		}
	}
	var badges []outlineBadge
	badgeW := 0
	if gb, gw := p.rowGutterBadges(tk, selected, pal, s); gw > 0 && textW-gw >= 8 {
		badges, badgeW = gb, gw
		textW -= gw
	}
	lines, truncate, overflowLine := outlineDisplayLines(tk, pills, textW, selected, false, wrap, maxLines)
	var noteLines []string
	var noteOverflow bool
	if hasTaskNotes(tk) && p.notesInlineExpanded(tk.ID, s) {
		noteLines, noteOverflow = inlineNoteLines(tk, textW, defaultInlineNotesLines)
	}
	return modalRowLayout{
		kind:         kind,
		lines:        lines,
		noteLines:    noteLines,
		noteOverflow: noteOverflow,
		indent:       indent,
		markerW:      markerW,
		textX:        textX,
		textW:        textW,
		showPrio:     showPrio,
		showStatus:   showStatus,
		foldBadge:    foldBadge,
		badges:       badges,
		badgeW:       badgeW,
		truncate:     truncate,
		overflowLine: overflowLine,
	}
}

func (p *Page) drawModal(c page.Canvas, s page.Snapshot) {
	box, pal := c.Area, c.Palette
	c.Screen.DrawBox(box, pal.Focus, pal.Surface, true)
	x := box.X + 2
	iw := max(12, box.W-4)
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	p.index.of(s)
	fv := p.foldView(s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	curIdx := p.b.at(len(tasks))
	today := todayISO(s)
	foldW := 0
	if folding && fv.hasTree() {
		foldW = 2
	}

	var hx int
	if p.b.isEditing() {
		hx = c.Screen.DrawBadge(x, y, x+iw, "TASKS · INSERT", pal.Bg, pal.Emerald, true) + 1
	} else {
		hx = c.Screen.DrawBadge(x, y, x+iw, "TASKS · FOCUSED", pal.Bg, pal.Focus, true) + 1
	}
	if len(tasks) > 0 {
		hx = c.Screen.DrawTruncated(hx, y, max(0, x+iw-hx-14), fmt.Sprintf("%d/%d", curIdx+1, len(tasks)), pal.Muted, pal.Surface, 0) + 1
	}
	if sc, hasScope := page.ActiveScope(s); hasScope && !sc.IsEmpty() && hx+4 < x+iw-10 {
		scopeCol := pal.SemanticColor(cmp.Or(sc.Color, domain.DefaultScopeColor))
		if scopeCol == pal.Focus || scopeCol.IsDefault() {
			scopeCol = pal.Violet
		}
		chip := sc.Icon + " " + render.Truncate(sc.Title, 16)
		c.Screen.DrawBadge(hx, y, x+iw-10, chip, pal.Bg, scopeCol, true)
	}
	y++
	c.Screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	if len(tasks) == 0 {
		c.Screen.DrawTruncated(x, y, iw, "No tasks yet. Press o or enter to create one.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		listAvail := max(1, footerY-y)
		outline := isOutlineLayout(s)
		wrap := tasksWrapEnabled(s)
		maxLines := modalExpandMaxLines(s, listAvail)
		spans, _, caretRow := p.measureModal(iw, listAvail, tasks, curIdx, fv, folding, s)
		winTop := p.oScroll.topLine()
		if curIdx >= 0 && curIdx < len(tasks) && p.b.editingTask(tasks[curIdx].ID) {
			caretLine := spans[curIdx].start + caretRow
			if caretLine < winTop {
				winTop = caretLine
			} else if caretLine >= winTop+listAvail {
				winTop = caretLine - listAvail + 1
			}
		}
		var sticky []int
		if tasksStickyAncestors(s) {
			sticky = computeStickyAncestors(tasks, spans, fv, curIdx, winTop, listAvail)
		}
		contentTop := winTop + len(sticky)
		winEnd := winTop + listAvail
		firstRow := -1
		rendered := 0
		taskIcon, taskColName := s.Style("task")
		gutterStyled := tasksGutterStylingEnabled(s)
		doneStrike := tasksDoneStrikethroughEnabled(s)
		focusPlainTitle := tasksFocusPlainTitleEnabled(s)
		keepSpacers := tasksKeepSpacersEnabled(s)
		visualLines := readlineVisualLines(s)
		pills := refpill.For(s)
		leftMatcher := tasksLeftMatcher(s)
		leftHighlight := !leftMatcher.IsEmpty() && s.Flag("ui.filter_highlight", true)
		for si, ancIdx := range sticky {
			drawStickyRow(c.Screen, x-1, x, y+si, iw+1, max(0, iw-22), true, outline, folding, tasks[ancIdx], fv, taskIcon, taskColName, pal.SurfaceHi, pal)
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: x - 1, Y: y + si, W: iw + 1, H: 1},
				Scope: "modal",
				Kind:  "task_row",
				ID:    tasks[ancIdx].ID,
				Index: ancIdx,
			})
		}
		if splitIdx := fv.doneSplitIndex(); splitIdx > 0 && splitIdx < len(spans) {
			divVY := spans[splitIdx].start - doneDividerRowOffset
			if divVY >= contentTop && divVY < winEnd {
				ry := y + (divVY - winTop)
				drawDoneSectionDivider(c.Screen, x, ry, iw, fv.doneCount(), pal.Surface, pal)
			}
		}
		for i, tk := range tasks {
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
			selected := i == curIdx
			editing := p.b.editingTask(tk.ID)
			hidden := 0
			if folding && p.b.isCollapsed(tk.ID) {
				hidden = fv.descendantCount(tk.ID)
			}
			lay := p.layoutModalRow(x, iw, pal, tk, fv, outline, foldW, hidden, selected, editing, wrap, maxLines, visualLines, pills, s)
			runningGrad := !editing && tk.TaskBody() != "" && tasksRunningGradientEnabled(s) && p.index.hasRunningPane(tk.ID)

			bg := pal.Surface
			if selected || editing {
				bg = pal.FocusBg
			}

			st := tk.StringProp("status")
			prio := tk.StringProp("priority")
			starred := tk.BoolProp("starred")
			unstyled := isTaskUnstyled(tk)
			var gStyle taskGutterStyle
			blankSpacer := !editing && keepSpacers && isBlankSpacerTask(tk)
			var tIcon string
			var tCol, fg vt.Color
			var markerAttr, attrs vt.Attr
			if gutterStyled {
				gStyle = resolveTaskGutterStyle(lay.kind, st, prio, starred, selected, taskIcon, taskColName, pal)
				tIcon, tCol, markerAttr, fg, attrs = gStyle.marker, gStyle.markerFG, gStyle.markerAttr, gStyle.titleFG, gStyle.titleAttr
				if tk.TaskBody() == "" {
					fg = pal.Muted
					attrs = vt.AttrItalic
				} else if isTaskStatusDone(tk) {
					if doneStrike {
						fg, attrs = applyDoneTaskStyle(st, doneStrike, fg, attrs, pal)
						tCol = nonFocusGutterColor(tCol, pal)
					} else {
						attrs = vt.AttrDim
					}
				}
			} else if outline {
				tIcon, tCol, markerAttr, fg, attrs = outlineNodeColors(lay.kind, st, starred, selected, taskIcon, taskColName, pal)
				if tk.TaskBody() == "" {
					fg = pal.Muted
					attrs = vt.AttrItalic
				} else if isTaskStatusDone(tk) {
					if doneStrike {
						fg, attrs = applyDoneTaskStyle(st, doneStrike, fg, attrs, pal)
						tCol = nonFocusGutterColor(tCol, pal)
					} else {
						attrs = vt.AttrDim
					}
				}
			} else {
				tIcon, tCol = taskIcon, pal.SemanticColor(taskColName)
				markerAttr = vt.AttrBold
				if isTaskStatusDone(tk) {
					tIcon, tCol = "✓", nonFocusGutterColor(pal.Muted, pal)
				} else if st == "in_progress" {
					tCol = pal.SemanticColor(st)
				}
				fg = pal.Text
				if tk.TaskBody() == "" {
					fg = pal.Muted
					attrs = vt.AttrItalic
				} else if isTaskStatusDone(tk) {
					if doneStrike {
						fg, attrs = applyDoneTaskStyle(st, doneStrike, fg, attrs, pal)
					} else {
						fg = pal.Muted
						attrs = vt.AttrDim
					}
				} else {
					if selected {
						attrs = vt.AttrBold
					}
					fg, attrs = render.StarredText(starred, fg, attrs, pal)
				}
			}
			if tk.TaskBody() != "" {
				fg, attrs = resolveTaskTitleStyle(unstyled, selected, editing, focusPlainTitle, fg, attrs, pal)
			}

			for li := range lay.lines {
				vy := sp.start + li
				if vy < contentTop || vy >= winEnd {
					continue
				}
				ry := y + (vy - winTop)
				if selected || editing {
					c.Screen.FillRect(render.Rect{X: x - 1, Y: ry, W: iw + 1, H: 1}, ' ', pal.Text, bg, 0)
					c.Screen.SetCell(x-1, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				} else if gutterStyled && !blankSpacer && gStyle.barRune != 0 {
					if li == 0 {
						c.Screen.DrawText(x-1, ry, 1, string(gStyle.barRune), gStyle.barFG, bg, gStyle.barAttr)
					} else {
						c.Screen.DrawText(x-1, ry, 1, "▏", gStyle.barFG, bg, vt.AttrDim)
					}
				}
				gx := c.Screen.DrawStarGutter(x, ry, starred && li == 0, bg, pal)
				if blankSpacer {
					if li == 0 && folding && fv.hasTree() && fv.hasChildren(tk.ID) {
						if p.b.isCollapsed(tk.ID) {
							c.Screen.DrawText(gx+lay.indent, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
						} else {
							c.Screen.DrawText(gx+lay.indent, ry, 2, "▾", pal.Muted, bg, 0)
						}
					}
					continue
				}
				if li == 0 {
					if folding && fv.hasTree() && fv.hasChildren(tk.ID) {
						if p.b.isCollapsed(tk.ID) {
							c.Screen.DrawText(gx+lay.indent, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
						} else {
							c.Screen.DrawText(gx+lay.indent, ry, 2, "▾", pal.Muted, bg, 0)
						}
					}
					c.Screen.DrawText(gx+lay.indent+foldW, ry, lay.markerW, tIcon, tCol, bg, markerAttr)
					if td := tk.StringProp("todayDate"); (td != "" || fv.todayByParent(tk.ID)) && iw-lay.indent > 14 {
						if fv.todayByParent(tk.ID) {
							c.Screen.DrawText(gx+lay.indent+foldW+lay.markerW, ry, 2, "☀", pal.Muted, bg, 0)
						} else if td == today {
							c.Screen.DrawText(gx+lay.indent+foldW+lay.markerW, ry, 2, "☀", pal.Amber, bg, vt.AttrBold)
						} else {
							c.Screen.DrawText(gx+lay.indent+foldW+lay.markerW, ry, 2, "◌", pal.Muted, bg, 0)
						}
					}
					if !editing {
						rx := x + iw
						if lay.showStatus {
							rx -= 12
							c.Screen.DrawTruncated(rx+1, ry, 11, st, pal.SemanticColor(st), bg, 0)
						}
						if lay.showPrio {
							rx -= 4
							prio := tk.StringProp("priority")
							c.Screen.DrawText(rx+1, ry, 3, prio, pal.SemanticColor(prio), bg, vt.AttrBold)
						}
						if lay.foldBadge != "" {
							rx -= len(lay.foldBadge) + 1
							c.Screen.DrawText(rx+1, ry, len(lay.foldBadge), lay.foldBadge, pal.Cyan, bg, vt.AttrBold)
						}
						if lay.badgeW > 0 {
							rx -= lay.badgeW
							drawOutlineBadges(c.Screen, rx+1, ry, render.Rect{X: x - 1, Y: ry, W: iw + 1, H: 1}, tk, lay.badges, bg)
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
					look := refpill.Look{FG: fg, BG: bg, Attrs: attrs, Live: selected, Cut: lay.truncate}
					if runningGrad {
						look.Plain = p.gradient.painter(c.Screen, bg, attrs, pal)
					}
					pills.Draw(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], look, pal)
				} else if leftHighlight {
					spans := leftMatcher.Spans(lay.lines[li])
					if len(spans) > 0 {
						searchbox.DrawHighlighted(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], fg, bg, attrs, spans, pal, true)
					} else if runningGrad {
						drawGradientText(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], bg, attrs, p.gradient.frameIndex(), lay.truncate, pal)
					} else if lay.truncate {
						c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], fg, bg, attrs)
					} else {
						c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], fg, bg, attrs)
					}
				} else if runningGrad {
					drawGradientText(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], bg, attrs, p.gradient.frameIndex(), lay.truncate, pal)
				} else if lay.truncate {
					c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], fg, bg, attrs)
				} else {
					c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], fg, bg, attrs)
				}
			}
			for ni, nl := range lay.noteLines {
				vy := sp.start + len(lay.lines) + ni
				if vy >= contentTop && vy < winEnd {
					ry := y + (vy - winTop)
					if selected || editing {
						c.Screen.FillRect(render.Rect{X: x - 1, Y: ry, W: iw + 1, H: 1}, ' ', pal.Text, bg, 0)
						c.Screen.SetCell(x-1, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
					}
					drawInlineNoteLine(c.Screen, lay.textX, ry, max(0, x+iw-lay.textX), nl, ni == 0, lay.noteOverflow && ni == len(lay.noteLines)-1, bg, pal)
				}
			}
			if visStart, visEnd := max(sp.start, contentTop), min(sp.end, winEnd); visStart < visEnd {
				c.Screen.AddHit(render.HitZone{
					Rect:  render.Rect{X: x - 1, Y: y + (visStart - winTop), W: iw + 1, H: visEnd - visStart},
					Scope: "modal",
					Kind:  "task_row",
					ID:    tk.ID,
					Index: i,
				})
			}
		}
		c.Screen.DrawScrollBadge(x+iw, box.Y+1, max(0, firstRow), rendered, len(tasks), pal, pal.Surface)
	}

	if p.b.isEditing() {
		c.Screen.DrawTruncated(x, footerY, iw, "type title · enter save+new · tab/S-tab indent · Readline · esc normal", pal.Muted, pal.Surface, 0)
	} else {
		c.Screen.DrawTruncated(x, footerY, iw, "j/k move · space/za fold · zM/zR all · i/A/enter edit · o/O new · tab/S-tab indent · esc/T close", pal.Muted, pal.Surface, 0)
	}
}
