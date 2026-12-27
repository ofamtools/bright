package today

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

func (p *Page) settle(s page.Snapshot) {
	if p.lastW <= 0 || p.lastH <= 0 {
		return
	}
	p.settleList(p.board.cursor(p.modal), p.tasks(s), p.lastW, p.lastH, todayViewsEnabled(s))
}

func (p *Page) settleList(l *list.List, tasks []domain.Record, w, h int, tabsOn bool) {
	var availH, titleW int
	if p.modal {
		iw := max(12, w-4)
		chrome := 8
		if tabsOn {
			chrome = 9
		}
		availH = max(1, h-chrome)
		titleW = max(8, iw-36-render.StarGutterWidth)
	} else {
		if w < 30 || h < 10 {
			return
		}
		bodyW := w - 4
		leftW := max(28, bodyW*42/100)
		availH = max(1, h-5)
		titleW = max(8, leftW-18-render.StarGutterWidth)
	}
	cur := l.At(len(tasks))
	l.SettleHeights(len(tasks), availH, func(row int, _ bool) int {
		if row != cur {
			return 1
		}
		lines, _, _ := render.WrapCells(cmp.Or(tasks[row].TaskBody(), tasks[row].Title()), 0, titleW)
		return max(1, len(lines))
	})
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func (p *Page) drawViewTabs(c page.Canvas, x, y, w int, scope string, bg vt.Color, s page.Snapshot) {
	pal := c.Palette
	maxX := x + w
	active := p.activeView(s)
	tx := x
	for i, id := range domain.TodayViews() {
		if tx >= maxX {
			break
		}
		cnt := len(p.tasksForView(s, id))
		label := fmt.Sprintf("%s (%d)", todayViewLabel(id), cnt)
		startX := tx
		var endX int
		if id == active {
			endX = c.Screen.DrawBadge(tx, y, maxX, "["+label+"]", pal.Bg, pal.Amber, true)
			tx = endX + 1
		} else {
			endX = c.Screen.DrawTruncated(tx, y, max(0, maxX-tx), label, pal.TextDim, bg, 0)
			tx = endX + 2
		}
		if endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y, W: endX - startX, H: 1},
				Scope: scope,
				Kind:  "today_tab",
				ID:    id,
				Index: i,
			})
		}
	}
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if p.modal {
		p.drawModal(c, s)
	} else {
		p.drawFull(c, s)
	}
}

// drawFull shows the day's tasks on the left and the selected one's progress on the right.
func (p *Page) drawFull(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 30 || r.H < 10 {
		return
	}
	date := p.day(s)
	isToday := date == today(s)
	dates := days(s)

	// Top header strip
	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	hx := r.X + 2
	tag := "☀ TODAY · " + date
	tagBG := pal.Amber
	if !isToday {
		tag = "◌ PAST DAY · " + date
		tagBG = pal.Cyan
	}
	hx = c.Screen.DrawBadge(hx, r.Y, r.X+r.W-2, tag, pal.Bg, tagBG, true) + 2
	if len(dates) > 1 {
		hx = c.Screen.DrawText(hx, r.Y, 24, fmt.Sprintf("‹ h/l %d day(s) ›", len(dates)), pal.TextDim, pal.Surface, 0) + 2
	}
	hints := "a add task · t toggle today · R rollover · S sweep · enter checklist · g Y modal"
	if todayViewsEnabled(s) {
		hints = "alt+y view · " + hints
	}
	c.Screen.DrawTruncated(hx, r.Y, max(0, r.X+r.W-hx-2), hints, pal.Muted, pal.Surface, 0)

	body := render.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 3}
	tasks := p.tasks(s)
	tabsOn := todayViewsEnabled(s)
	looked := *p.board.cursor(false)
	if p.lastH == 0 {
		p.settleList(&looked, tasks, r.W, r.H, tabsOn)
	}
	cur := looked.At(len(tasks))
	start := looked.Top()

	leftW := max(28, body.W*42/100)
	rightX := body.X + leftW + 2
	rightW := max(20, body.W-leftW-2)

	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: body.X, Y: body.Y, W: leftW, H: body.H}, Scope: "page", Kind: "region", ID: "list"})
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: rightX, Y: body.Y, W: rightW, H: body.H}, Scope: "page", Kind: "region", ID: "detail"})

	// Left: Today Task List (with switchable Assigned | Created & Modified tabs)
	if tabsOn {
		p.drawViewTabs(c, body.X, body.Y, leftW, "page", pal.Bg, s)
	} else {
		c.Screen.DrawTruncated(body.X, body.Y, leftW, fmt.Sprintf("TODAY LIST (%d)", len(tasks)), pal.Amber, pal.Bg, vt.AttrBold)
	}
	c.Screen.DrawHLine(body.X, body.Y+1, leftW, pal.Border, pal.Bg)
	ly := body.Y + 2
	if len(tasks) == 0 {
		emptyMsg := "No tasks on " + date + ". Press a to add a task or h/l to browse past days."
		if tabsOn {
			emptyMsg = fmt.Sprintf("No %s tasks on %s. Press alt+y to switch views or h/l for other days.", todayViewLabel(p.activeView(s)), date)
		}
		c.Screen.DrawTruncated(body.X, ly+1, leftW, emptyMsg, pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		titleW := max(8, leftW-18-render.StarGutterWidth)
		rendered := 0
		for i := start; i < len(tasks); i++ {
			tk := tasks[i]
			if ly >= body.Y+body.H {
				break
			}
			rendered++
			sel := i == cur && c.Live
			starred := tk.BoolProp("starred")
			bg := pal.Bg
			if sel {
				bg = pal.FocusBg
			}
			prog := progress(tk, s)
			hGlyph, hCol := healthGlyph(prog.Health, pal)
			titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
			lines := []string{tk.Title()}
			if sel {
				lines, _, _ = render.WrapCells(cmp.Or(tk.TaskBody(), tk.Title()), 0, titleW)
			}
			rowStartY := ly
			for li, ln := range lines {
				if ly >= body.Y+body.H {
					break
				}
				if sel {
					c.Screen.FillRect(render.Rect{X: body.X, Y: ly, W: leftW, H: 1}, ' ', pal.Text, bg, 0)
					c.Screen.SetCell(body.X, ly, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
				gx := c.Screen.DrawStarGutter(body.X+1, ly, starred && li == 0, bg, pal)
				lineW := titleW
				if li == 0 {
					c.Screen.DrawText(gx, ly, 2, hGlyph, hCol, bg, vt.AttrBold)
					c.Screen.DrawText(body.X+leftW-12, ly, 12, strings.ToUpper(prog.Health), hCol, bg, 0)
					if !sel { // the selected text is wrapped to titleW; its dots stand in the detail panel
						dotsLeft := page.DrawRightDots(c.Screen, gx+10, body.X+leftW-13, ly, tk, bg, pal, s)
						lineW = min(lineW, max(6, dotsLeft-(gx+2)))
					}
				}
				if sel {
					c.Screen.DrawText(gx+2, ly, lineW, ln, titleFG, bg, titleAttr)
				} else {
					c.Screen.DrawTruncated(gx+2, ly, lineW, ln, titleFG, bg, titleAttr)
				}
				ly++
			}
			if ly > rowStartY {
				c.Screen.MarkRecord(tk, render.Rect{X: body.X, Y: rowStartY, W: leftW, H: ly - rowStartY})
				c.Screen.AddHit(render.HitZone{
					Rect:  render.Rect{X: body.X, Y: rowStartY, W: leftW, H: ly - rowStartY},
					Scope: "page", Kind: "row", ID: tk.ID, Index: i,
				})
			}
		}
		c.Screen.DrawScrollBadge(body.X+leftW, body.Y, start, rendered, len(tasks), pal, pal.Bg)
	}

	// Vertical divider
	c.Screen.DrawVLine(body.X+leftW+1, body.Y, body.H, pal.Border, pal.Bg)

	// Right: Short, Task-Specific Today Progress Update (Status + Blocked + What You Can Do + What Agents Can Do)
	if len(tasks) == 0 {
		return
	}
	selTask := tasks[cur]
	prog := progress(selTask, s)
	ry := body.Y
	pills := refpill.For(s)
	hdrLines := view.Rich(s, pills, cmp.Or(selTask.TaskBody(), selTask.Title()), max(8, rightW-2))
	for hi, hl := range hdrLines {
		if ry >= body.Y+body.H-2 {
			break
		}
		if hi == 0 {
			c.Screen.DrawText(rightX, ry, 2, "◆ ", pal.Text, pal.Bg, vt.AttrBold)
		}
		look := refpill.Look{FG: pal.Text, BG: pal.Bg}
		if hi == 0 {
			look.Attrs = vt.AttrBold
		}
		hl.Draw(c.Screen, rightX+2, ry, max(8, rightW-2), pills, look, pal)
		ry++
	}
	_, hCol := healthGlyph(prog.Health, pal)
	c.Screen.DrawBadge(rightX, ry, rightX+rightW, strings.ToUpper(prog.Health), pal.Bg, hCol, true)
	c.Screen.DrawTruncated(rightX+len(prog.Health)+4, ry, max(8, rightW-len(prog.Health)-4), prog.StatusLine, pal.Text, pal.Bg, 0)
	ry++
	if tabsOn && ry < body.Y+body.H-2 {
		mem := domain.TaskTodayMembership(selTask, date, page.TodayTasks(s, date), s.Now().Local().Location())
		bx := rightX
		if lbl := mem.AssignedLabel(); lbl != "" {
			bx = c.Screen.DrawBadge(bx, ry, rightX+rightW, "☀ "+lbl, pal.Bg, pal.Amber, true) + 1
		}
		if lbl := mem.ActivityLabel(); lbl != "" && bx < rightX+rightW-2 {
			c.Screen.DrawBadge(bx, ry, rightX+rightW, "✎ "+lbl, pal.Bg, pal.Cyan, true)
		}
		ry++
	}
	if ry < body.Y+body.H-2 {
		if n := page.DrawDetailDots(c.Screen, rightX, ry, rightW, selTask, pal.Bg, pal, s); n > 0 {
			ry += n
		}
	}
	ry++

	if len(prog.BlockedOn) > 0 && ry < body.Y+body.H-2 {
		c.Screen.DrawText(rightX, ry, rightW, "BLOCKED / WAITING ON", pal.Rose, pal.Bg, vt.AttrBold)
		ry++
		for _, bl := range prog.BlockedOn {
			if ry >= body.Y+body.H-2 {
				break
			}
			c.Screen.DrawTruncated(rightX+1, ry, rightW-1, "• "+bl, pal.Rose, pal.Bg, 0)
			ry++
		}
		ry++
	}

	if ry < body.Y+body.H-2 {
		c.Screen.DrawTruncated(rightX, ry, rightW, "WHAT YOU CAN DO  (enter: open detailed checklist)", pal.Amber, pal.Bg, vt.AttrBold)
		ry++
		for _, act := range prog.UserActions {
			if ry >= body.Y+body.H-2 {
				break
			}
			c.Screen.DrawTruncated(rightX+1, ry, rightW-1, "☐ "+act, pal.Text, pal.Bg, 0)
			ry++
		}
		ry++
	}

	if ry < body.Y+body.H-2 {
		c.Screen.DrawText(rightX, ry, rightW, "WHAT AGENTS CAN DO", pal.Cyan, pal.Bg, vt.AttrBold)
		ry++
		if len(prog.AgentActions) == 0 {
			c.Screen.DrawTruncated(rightX+1, ry, rightW-1, "• No agent panes assigned — press d to dispatch", pal.Muted, pal.Bg, vt.AttrItalic)
			ry++
		} else {
			for _, aa := range prog.AgentActions {
				if ry >= body.Y+body.H-2 {
					break
				}
				c.Screen.DrawTruncated(rightX+1, ry, rightW-1, fmt.Sprintf("▸ %s: %s", aa.AgentName, aa.Summary), pal.TextDim, pal.Bg, 0)
				ry++
			}
		}
	}
}

func (p *Page) drawModal(c page.Canvas, s page.Snapshot) {
	box, pal := c.Area, c.Palette
	c.Screen.DrawBox(box, pal.Amber, pal.Surface, true)
	x := box.X + 2
	iw := max(12, box.W-4)
	maxX := box.X + box.W - 2
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	date := p.day(s)
	dates := days(s)
	lbl := "☀ TODAY · " + date
	if date != today(s) {
		lbl = "◌ PAST DAY · " + date
	}
	hx := c.Screen.DrawBadge(x, y, maxX, lbl, pal.Bg, pal.Amber, true) + 2
	c.Screen.DrawTruncated(hx, y, max(8, maxX-hx), fmt.Sprintf("‹ h/l %d day(s) › · a add · R rollover · S sweep · o page", len(dates)), pal.Muted, pal.Surface, 0)
	y++
	tabsOn := todayViewsEnabled(s)
	if tabsOn {
		p.drawViewTabs(c, x, y, iw, "modal", pal.Surface, s)
		y++
	}
	c.Screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	tasks := p.tasks(s)
	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: x - 1, Y: y, W: iw + 1, H: max(1, footerY-y)},
		Scope: "modal", Kind: "region", ID: "list",
	})
	looked := *p.board.cursor(true)
	if p.lastH == 0 {
		p.settleList(&looked, tasks, box.W, box.H, tabsOn)
	}
	cur := looked.At(len(tasks))
	start := looked.Top()
	if len(tasks) == 0 {
		emptyMsg := "No tasks on " + date + ". Press a to add a task to Today, or h/l to view past days."
		if tabsOn {
			emptyMsg = fmt.Sprintf("No %s tasks on %s. Press alt+y to switch views or h/l for other days.", todayViewLabel(p.activeView(s)), date)
		}
		c.Screen.DrawTruncated(x, y+1, iw, emptyMsg, pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		titleW := max(8, iw-36-render.StarGutterWidth)
		rendered := 0
		for i := start; i < len(tasks); i++ {
			tk := tasks[i]
			if y >= footerY-3 {
				break
			}
			rendered++
			bg := pal.Surface
			sel := i == cur
			starred := tk.BoolProp("starred")
			if sel {
				bg = pal.FocusBg
			}
			prog := progress(tk, s)
			g, col := healthGlyph(prog.Health, pal)
			titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
			lines := []string{tk.Title()}
			if sel {
				lines, _, _ = render.WrapCells(cmp.Or(tk.TaskBody(), tk.Title()), 0, titleW)
			}
			rowStartY := y
			for li, ln := range lines {
				if y >= footerY-3 {
					break
				}
				if sel {
					c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 1, H: 1}, ' ', pal.Text, bg, 0)
					c.Screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
				gx := c.Screen.DrawStarGutter(x, y, starred && li == 0, bg, pal)
				lineW := titleW
				if li == 0 {
					c.Screen.DrawText(gx, y, 2, g, col, bg, vt.AttrBold)
					c.Screen.DrawTruncated(x+max(10, iw-33), y, 33, prog.StatusLine, col, bg, 0)
					if !sel { // the selected text is wrapped to titleW; its dots stand in the preview below
						dotsLeft := page.DrawRightDots(c.Screen, gx+10, x+max(10, iw-34), y, tk, bg, pal, s)
						lineW = min(lineW, max(6, dotsLeft-(gx+2)))
					}
				}
				if sel {
					c.Screen.DrawText(gx+2, y, lineW, ln, titleFG, bg, titleAttr)
				} else {
					c.Screen.DrawTruncated(gx+2, y, lineW, ln, titleFG, bg, titleAttr)
				}
				y++
			}
			if y > rowStartY {
				c.Screen.MarkRecord(tk, render.Rect{X: x - 1, Y: rowStartY, W: iw + 1, H: y - rowStartY})
				c.Screen.AddHit(render.HitZone{
					Rect:  render.Rect{X: x - 1, Y: rowStartY, W: iw + 1, H: y - rowStartY},
					Scope: "modal", Kind: "row", ID: tk.ID, Index: i,
				})
			}
		}
		c.Screen.DrawScrollBadge(x+iw, box.Y+1, start, rendered, len(tasks), pal, pal.Surface)
		// Compact preview of selected task's checklist actions
		sel := tasks[cur]
		prog := progress(sel, s)
		if y+2 < footerY {
			y++
			c.Screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
			y++
			nextEnd := page.DrawRightDots(c.Screen, x+24, x+iw, y, sel, pal.Surface, pal, s)
			c.Screen.DrawTruncated(x, y, nextEnd-x, "Next for you: "+cmp.Or(firstOrEmpty(prog.UserActions), "All clear")+"  (enter: detailed checklist)", pal.Amber, pal.Surface, 0)
		}
	}
	footer := "j/k move · h/l past days · a add · t toggle · R rollover · S sweep · enter checklist · o full page · esc close"
	if tabsOn {
		footer = "alt+y view · " + footer
	}
	c.Screen.DrawTruncated(x, footerY, iw, footer, pal.Muted, pal.Surface, 0)
}

func healthGlyph(health string, pal render.Palette) (string, vt.Color) {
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

func firstOrEmpty(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
