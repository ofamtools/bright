package tasks

import (
	"cmp"
	"fmt"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

func (p *Page) settleModal(w, h int, s page.Snapshot) {
	tasks := allTasks(s)
	if len(tasks) == 0 {
		p.outline.Reset()
		return
	}
	curIdx := p.b.at(len(tasks))
	iw := max(12, w-4)
	listAvail := max(1, h-5)
	p.outline.Select(curIdx, len(tasks))
	p.outline.ScrollHeights(len(tasks), listAvail, func(i int, _ bool) int {
		tk := tasks[i]
		lines, _, _, _, _, _, _, _ := p.modalRowLines(2, iw, tk, i == curIdx, p.b.editingTask(tk.ID))
		return max(1, len(lines))
	})
}

func taskModalLayout(x, iw int, tk domain.Record, editing bool) (indent, textX, textW int, showPrio, showStatus bool) {
	indent = max(0, min((tk.IntProp("level")-1)*2, max(0, iw-22)))
	textX = x + render.StarGutterWidth + indent + 2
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

func (p *Page) modalRowLines(x, iw int, tk domain.Record, selected, editing bool) ([]string, int, int, int, int, int, bool, bool) {
	indent, textX, textW, showPrio, showStatus := taskModalLayout(x, iw, tk, editing)
	if editing {
		caret, _ := p.b.editCaret()
		lines, curRow, curCol := render.WrapCells(p.b.editText(), caret, textW)
		return lines, curRow, curCol, indent, textX, textW, showPrio, showStatus
	}
	title := cmp.Or(tk.StringProp("title"), "(empty task)")
	if selected {
		full := cmp.Or(tk.TaskBody(), title)
		lines, _, _ := render.WrapCells(full, 0, textW)
		return lines, 0, 0, indent, textX, textW, showPrio, showStatus
	}
	return []string{title}, 0, 0, indent, textX, textW, showPrio, showStatus
}

func (p *Page) drawModal(c page.Canvas, s page.Snapshot) {
	box, pal := c.Area, c.Palette
	c.Screen.DrawBox(box, pal.Focus, pal.Surface, true)
	x := box.X + 2
	iw := max(12, box.W-4)
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	tasks := allTasks(s)
	curIdx := p.b.at(len(tasks))
	today := todayISO(s)

	var hx int
	if p.b.isEditing() {
		hx = c.Screen.DrawBadge(x, y, x+iw, "TASKS · INSERT", pal.Bg, pal.Emerald, true) + 1
	} else {
		hx = c.Screen.DrawBadge(x, y, x+iw, "TASKS · FOCUSED", pal.Bg, pal.Focus, true) + 1
	}
	if len(tasks) > 0 {
		c.Screen.DrawTruncated(hx, y, max(0, x+iw-hx-14), fmt.Sprintf("%d/%d", curIdx+1, len(tasks)), pal.Muted, pal.Surface, 0)
	}
	y++
	c.Screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	if len(tasks) == 0 {
		c.Screen.DrawTruncated(x, y, iw, "No tasks yet. Press o or enter to create one.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		start := p.outline.Top()
		rendered := 0
		taskIcon, taskColName := s.Style("task")
		for i := start; i < len(tasks) && y < footerY; i++ {
			tk := tasks[i]
			selected := i == curIdx
			editing := p.b.editingTask(tk.ID)
			lines, curRow, curCol, indent, textX, textW, showPrio, showStatus := p.modalRowLines(x, iw, tk, selected, editing)
			rendered++

			avail := footerY - y
			lineStart := 0
			if len(lines) > avail && editing && curRow >= avail {
				lineStart = curRow - avail + 1
			}
			lineEnd := min(len(lines), lineStart+avail)

			bg := pal.Surface
			if selected || editing {
				bg = pal.FocusBg
			}

			st := tk.StringProp("status")
			starred := tk.BoolProp("starred")
			tIcon, tCol := taskIcon, pal.SemanticColor(taskColName)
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
				fg, attrs = render.StarredText(starred, fg, attrs, pal)
			}

			for li := lineStart; li < lineEnd; li++ {
				ry := y + (li - lineStart)
				if selected || editing {
					c.Screen.FillRect(render.Rect{X: x - 1, Y: ry, W: iw + 1, H: 1}, ' ', pal.Text, bg, 0)
					c.Screen.SetCell(x-1, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
				gx := c.Screen.DrawStarGutter(x, ry, starred && li == 0, bg, pal)
				if li == 0 {
					c.Screen.DrawText(gx+indent, ry, 2, tIcon, tCol, bg, vt.AttrBold)
					if td := tk.StringProp("todayDate"); td != "" && iw-indent > 14 {
						if td == today {
							c.Screen.DrawText(gx+indent+2, ry, 2, "☀", pal.Amber, bg, vt.AttrBold)
						} else {
							c.Screen.DrawText(gx+indent+2, ry, 2, "◌", pal.Muted, bg, 0)
						}
					}
					if !editing {
						rx := x + iw
						if showStatus {
							rx -= 12
							c.Screen.DrawTruncated(rx+1, ry, 11, st, pal.SemanticColor(st), bg, 0)
						}
						if showPrio {
							rx -= 4
							prio := tk.StringProp("priority")
							c.Screen.DrawText(rx+1, ry, 3, prio, pal.SemanticColor(prio), bg, vt.AttrBold)
						}
					}
				}
				if editing {
					c.Screen.DrawText(textX, ry, textW, lines[li], pal.Emerald, bg, vt.AttrBold)
					if li == curRow {
						c.Screen.SetCursor(textX+min(curCol, max(textW-1, 0)), ry, true)
					}
				} else if selected {
					c.Screen.DrawText(textX, ry, textW, lines[li], fg, bg, attrs)
				} else {
					c.Screen.DrawTruncated(textX, ry, textW, lines[li], fg, bg, attrs)
				}
			}
			y += lineEnd - lineStart
		}
		c.Screen.DrawScrollBadge(x+iw, box.Y+1, start, rendered, len(tasks), pal, pal.Surface)
	}

	if p.b.isEditing() {
		c.Screen.DrawTruncated(x, footerY, iw, "type title · enter save+new · tab/S-tab indent · Readline · esc normal", pal.Muted, pal.Surface, 0)
	} else {
		c.Screen.DrawTruncated(x, footerY, iw, "j/k move · i/A/enter edit · o/O new · tab/S-tab indent · s status · r pipeline · esc/T close", pal.Muted, pal.Surface, 0)
	}
}
