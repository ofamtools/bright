package app

import (
	"cmp"
	"fmt"
	"unicode"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (a *App) tasksModalOpen() bool {
	return a.ui.overlay == overlayTasks
}

func (a *App) openTasksModal() {
	a.resetPrefixes()
	a.ui.overlay = overlayTasks
	a.ui.overlayInsert = false
}

func (a *App) closeTasksModal() {
	if a.ui.taskEditing {
		a.commitTaskEdit()
	}
	a.ui.overlay = overlayNone
	a.ui.overlayInsert = false
}

// wrapEditableText soft-wraps text to width terminal cells while preserving all
// whitespace verbatim and computing the exact visual (row, col) of the rune cursor.
// Used for focused task titles and inline task insert editing so text wraps cleanly
// instead of truncating and the user always sees what they type.
func wrapEditableText(text string, cursor, width int) ([]string, int, int) {
	if width < 1 {
		width = 1
	}
	runes := []rune(text)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(runes) {
		cursor = len(runes)
	}

	runeCellWidth := func(r rune) int {
		if r == '\t' {
			return 1
		}
		rw := runewidth.RuneWidth(r)
		if rw < 0 {
			return 0
		}
		return rw
	}

	var lines []string
	var cur []rune
	curW := 0
	curRow, curCol := 0, 0
	placed := false

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\r' {
			if i == cursor && !placed {
				curRow, curCol, placed = len(lines), curW, true
			}
			continue
		}
		if r == '\n' {
			if i == cursor && !placed {
				curRow, curCol, placed = len(lines), curW, true
			}
			lines = append(lines, string(cur))
			cur = cur[:0]
			curW = 0
			continue
		}

		// Soft-wrap at the start of a word if the word overflows this line
		// but fits on a fresh line.
		if !unicode.IsSpace(r) && curW > 0 && (i == 0 || unicode.IsSpace(runes[i-1])) {
			wordW := 0
			for j := i; j < len(runes) && !unicode.IsSpace(runes[j]); j++ {
				wordW += runeCellWidth(runes[j])
			}
			if curW+wordW > width && wordW <= width {
				lines = append(lines, string(cur))
				cur = cur[:0]
				curW = 0
			}
		}

		rw := runeCellWidth(r)
		if curW > 0 && rw > 0 && curW+rw > width {
			lines = append(lines, string(cur))
			cur = cur[:0]
			curW = 0
		}
		if i == cursor && !placed {
			curRow, curCol, placed = len(lines), curW, true
		}
		cur = append(cur, r)
		curW += rw
	}
	if !placed {
		curRow = len(lines)
		curCol = curW
	}
	lines = append(lines, string(cur))
	return lines, curRow, curCol
}

func taskModalLayout(x, iw int, tk domain.Record, editing bool) (indent, textX, textW int, showPrio, showStatus bool) {
	indent = max(0, min((tk.IntProp("level")-1)*2, max(0, iw-22)))
	textX = x + starGutterWidth + indent + 2
	if tk.StringProp("todayDate") != "" && iw-indent > 14 {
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
	}
	textW = max(8, right-textX)
	return indent, textX, textW, showPrio, showStatus
}

// drawTasksModal renders the focusable, inline-editable Tasks outliner inside the
// reusable modal container (`T`). Focused and editing tasks wrap cleanly so full
// titles and live typing are always visible.
func (a *App) drawTasksModal(box render.Rect, pal render.Palette) {
	x := box.X + 2
	iw := max(12, box.W-4)
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	tasks := a.ui.cache.tasks
	curIdx := clampIdx(a.ui.taskIdx, len(tasks))

	var hx int
	if a.ui.taskEditing {
		hx = a.screen.DrawBadge(x, y, x+iw, "TASKS · INSERT", pal.Bg, pal.Emerald, true) + 1
	} else {
		hx = a.screen.DrawBadge(x, y, x+iw, "TASKS · FOCUSED", pal.Bg, pal.Focus, true) + 1
	}
	if len(tasks) > 0 {
		a.screen.DrawTruncated(hx, y, max(0, x+iw-hx-14), fmt.Sprintf("%d/%d", curIdx+1, len(tasks)), pal.Muted, pal.Surface, 0)
	}
	y++
	a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	listAvail := max(1, footerY-y)
	if len(tasks) == 0 {
		a.screen.DrawTruncated(x, y, iw, "No tasks yet. Press o or enter to create one.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		rowLines := func(i int) ([]string, int, int, int, int, int, bool, bool) {
			tk := tasks[i]
			selected := i == curIdx
			editing := a.ui.taskEditing && a.ui.taskEditID == tk.ID
			indent, textX, textW, showPrio, showStatus := taskModalLayout(x, iw, tk, editing)
			if editing {
				lines, curRow, curCol := wrapEditableText(a.ui.taskEditBuf.String(), a.ui.taskEditBuf.Cursor(), textW)
				return lines, curRow, curCol, indent, textX, textW, showPrio, showStatus
			}
			title := cmp.Or(tk.StringProp("title"), "(empty task)")
			if selected {
				full := cmp.Or(tk.TaskBody(), title)
				lines, _, _ := wrapEditableText(full, 0, textW)
				return lines, 0, 0, indent, textX, textW, showPrio, showStatus
			}
			return []string{title}, 0, 0, indent, textX, textW, showPrio, showStatus
		}

		start := a.computeVariableScrollWindow("tasks_modal", curIdx, len(tasks), listAvail, func(i, _ int) int {
			lines, _, _, _, _, _, _, _ := rowLines(i)
			return max(1, len(lines))
		})

		rendered := 0
		for i := start; i < len(tasks) && y < footerY; i++ {
			tk := tasks[i]
			selected := i == curIdx
			editing := a.ui.taskEditing && a.ui.taskEditID == tk.ID
			lines, curRow, curCol, indent, textX, textW, showPrio, showStatus := rowLines(i)
			rendered++

			avail := footerY - y
			lineStart := 0
			if len(lines) > avail {
				if editing && curRow >= avail {
					lineStart = curRow - avail + 1
				}
			}
			lineEnd := min(len(lines), lineStart+avail)

			bg := pal.Surface
			if selected || editing {
				bg = pal.FocusBg
			}

			st := tk.StringProp("status")
			starred := tk.BoolProp("starred")
			tIcon, tCol, _ := a.nounStyle("task", pal)
			if st == "done" {
				tIcon, tCol = "✓", pal.Muted
			} else if st == "in_progress" {
				tCol = pal.SemanticColor(st)
			}

			fg := pal.Text
			var attrs vt.Attr
			if tk.TaskBody() == "" {
				fg = pal.Muted
				attrs = vt.AttrItalic
			} else if st == "done" {
				fg = pal.Muted
				attrs = vt.AttrDim
			} else {
				if selected {
					attrs = vt.AttrBold
				}
				fg, attrs = starredTextStyle(starred, fg, attrs, pal)
			}

			for li := lineStart; li < lineEnd; li++ {
				ry := y + (li - lineStart)
				if selected || editing {
					a.screen.FillRect(render.Rect{X: x - 1, Y: ry, W: iw + 1, H: 1}, ' ', pal.Text, bg, 0)
					a.screen.SetCell(x-1, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
				gx := a.drawStarGutter(x, ry, starred && li == 0, bg, pal)
				if li == 0 {
					a.screen.DrawText(gx+indent, ry, 2, tIcon, tCol, bg, vt.AttrBold)
					if td := tk.StringProp("todayDate"); td != "" && iw-indent > 14 {
						if td == todayISO() {
							a.screen.DrawText(gx+indent+2, ry, 2, "☀", pal.Amber, bg, vt.AttrBold)
						} else {
							a.screen.DrawText(gx+indent+2, ry, 2, "◌", pal.Muted, bg, 0)
						}
					}
					if !editing {
						rx := x + iw
						if showStatus {
							rx -= 12
							a.screen.DrawTruncated(rx+1, ry, 11, st, pal.SemanticColor(st), bg, 0)
						}
						if showPrio {
							rx -= 4
							prio := tk.StringProp("priority")
							a.screen.DrawText(rx+1, ry, 3, prio, pal.SemanticColor(prio), bg, vt.AttrBold)
						}
					}
				}
				if editing {
					a.screen.DrawText(textX, ry, textW, lines[li], pal.Emerald, bg, vt.AttrBold)
					if li == curRow {
						a.screen.SetCursor(textX+min(curCol, max(textW-1, 0)), ry, true)
					}
				} else if selected {
					a.screen.DrawText(textX, ry, textW, lines[li], fg, bg, attrs)
				} else {
					a.screen.DrawTruncated(textX, ry, textW, lines[li], fg, bg, attrs)
				}
			}
			y += lineEnd - lineStart
		}
		a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(tasks), pal, pal.Surface)
	}

	if a.ui.taskEditing {
		a.screen.DrawTruncated(x, footerY, iw, "type title · enter save+new · tab/S-tab indent · Readline · esc normal", pal.Muted, pal.Surface, 0)
	} else {
		a.screen.DrawTruncated(x, footerY, iw, "j/k move · i/A/enter edit · o/O new · tab/S-tab indent · s status · p pipeline · esc/T close", pal.Muted, pal.Surface, 0)
	}
}

func (a *App) handleTasksModalKey(k keymap.Key) {
	if a.ui.taskEditing {
		a.handleTaskEditKey(k)
		return
	}
	switch k.Name {
	case "esc", "q", "T":
		a.closeTasksModal()
	case "i", "A", "enter":
		a.ui.vimCount = 0
		a.startTaskEdit(k.Name)
	case "o":
		a.ui.vimCount = 0
		a.insertTaskRelative(false)
	case "O":
		a.ui.vimCount = 0
		a.insertTaskRelative(true)
	case "tab":
		a.ui.vimCount = 0
		a.indentTaskInPlace(false)
	case "backtab":
		a.ui.vimCount = 0
		a.indentTaskInPlace(true)
	case "e":
		a.executeBoundAction("record.set", nil)
	case "d":
		a.executeBoundAction("record.delete", nil)
	case "*":
		a.executeBoundAction("record.toggle_star", nil)
	case ";":
		a.executeBoundAction("ui.actions.open", nil)
	case ":":
		a.executeBoundAction("ui.palette.open", nil)
	case "!":
		a.executeBoundAction("pane.run_shell", nil)
	case "?":
		a.executeBoundAction("ui.help.open", nil)
	}
}
