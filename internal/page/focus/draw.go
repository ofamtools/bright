package focus

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

const (
	minW, minH = 20, 10
	maxContent = 112

	listTop    = 5 // lines above the list
	listBottom = 4 // lines below it
	headings   = 4 // lines of a row with its headings
)

func greeting(hour int) string {
	switch {
	case hour < 12:
		return "Good morning"
	case hour < 17:
		return "Good afternoon"
	}
	return "Good evening"
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < minW || r.H < minH {
		return
	}
	x, w := r.X+4, r.W-8
	if w > maxContent {
		x, w = r.X+(r.W-maxContent)/2, maxContent
	}
	p.drawHeader(c, x, r.Y+1, w, s)

	y := r.Y + listTop
	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: max(1, r.H-listTop-listBottom)},
		Scope: "page", Kind: "region", ID: "list",
	})
	all := items(p.filter, s)
	if len(all) == 0 {
		c.Screen.DrawText(x, y+1, w, "No items in this Focus filter. Press f to switch filter or R to refresh summary reports.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	top := p.top(c, w, all)
	y, rendered := p.drawList(c, x, y, w, top, all, s)
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, rendered, len(all), pal, pal.Bg)

	if y+3 < r.Y+r.H {
		c.Screen.DrawText(x, y+1, w, "QUICK JUMP  (g y Today · g Y Today modal · g s Schedules · g A About · g U Upgrade · ctrl+o back)", pal.Blue, pal.Bg, vt.AttrBold)
		jx := x
		for num, label := range s.Pages() {
			jx = c.Screen.DrawText(jx, y+2, 4, "g"+num+" ", pal.Accent, pal.Bg, vt.AttrBold)
			jx = c.Screen.DrawText(jx, y+2, 12, label+"  ", pal.TextDim, pal.Bg, 0)
		}
	}
}

func (p *Page) drawHeader(c page.Canvas, x, y, w int, s page.Snapshot) {
	pal, now := c.Palette, s.Now()
	reports, running := unread(s), len(domain.RunningServices(s.Records("service")))
	open := 0
	for q := range page.Asks(s) {
		if domain.NeedsAnswer(q) {
			open++
		}
	}
	tasks := slices.Collect(s.Records("task"))
	today := len(page.TodayTasks(s, now.Local().Format(domain.DateISO)).Rows(tasks, tasks))

	c.Screen.DrawText(x, y, w, greeting(now.Hour())+" · Status Updates", pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawText(x, y+1, w, fmt.Sprintf("bright · %s · %d unread reports · %d running services · %d Today tasks · %d decisions",
		now.Format("Monday, 2 January"), reports, running, today, open), pal.Muted, pal.Bg, vt.AttrItalic)

	fx := x
	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: x - 1, Y: y + 2, W: w + 2, H: 1},
		Scope: "page", Kind: "region", ID: "filter",
	})
	if c.Live && p.inFilterBar() {
		c.Screen.FillRect(render.Rect{X: x - 1, Y: y + 2, W: w + 2, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
		c.Screen.SetCell(x-1, y+2, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
	}
	for i, label := range []string{"All", fmt.Sprintf("Unread (%d)", reports), "Read", fmt.Sprintf("Services (%d)", running), "Don't Care"} {
		startX := fx
		if c.Live && p.filterInside && p.filterCursor == filter(i) {
			fx = c.Screen.DrawBadge(fx, y+2, x+w, label, pal.Bg, pal.Focus, true) + 1
		} else {
			fx = c.Screen.DrawFilterChip(fx, y+2, x+w, label, p.filter == filter(i), pal)
		}
		endX := min(x+w, fx-1)
		if endX <= startX {
			endX = min(x+w, fx)
		}
		if endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y + 2, W: endX - startX, H: 1},
				Scope: "page", Kind: "tab", ID: filterNames[i], Index: i,
			})
		}
	}
	hint, hintColor, hintBG := "f filter · space preview · enter open · U read · D don't care · R refresh · g y Today · g s Sched", pal.Muted, pal.Bg
	if c.Live && p.filterInside {
		hint, hintColor, hintBG = "h/l pick · enter apply · esc back", pal.Focus, pal.FocusBg
	} else if c.Live && p.filterBar {
		hint, hintColor, hintBG = "FILTER BAR · enter browse · j/esc leave", pal.Focus, pal.FocusBg
	}
	c.Screen.DrawTruncated(fx+1, y+2, max(0, x+w-fx-1), hint, hintColor, hintBG, 0)
}

// top is the first visible row. The inset moves it only while it is there.
func (p *Page) top(c page.Canvas, w int, all []item) int {
	lines, cur, view := c.Area.H-listTop-listBottom, p.cursor.At(len(all)), p.cursor
	inset := c.Inset.Height(all[cur].record.Ref(), w, lines-headings)
	if inset > 0 {
		view.ScrollHeights(len(all), lines-inset, func(row int, first bool) int { return height(all, row, first) })
	}
	return view.Top()
}

// drawList returns the line after the last row, and the number of rows drawn.
func (p *Page) drawList(c page.Canvas, x, y, w, top int, all []item, s page.Snapshot) (next, rendered int) {
	pal, bottom := c.Palette, c.Area.Y+c.Area.H-listBottom
	cur := p.cursor.At(len(all))
	section, task := "", ""
	for i := top; i < len(all) && y < bottom; i++ {
		it := all[i]
		if it.section != section {
			if section != "" {
				y++
			}
			if y+2 >= bottom {
				break
			}
			c.Screen.DrawText(x, y, w, it.section, sectionColor(it.section, pal), pal.Bg, vt.AttrBold)
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: x - 1, Y: y, W: w + 2, H: 1},
				Scope: "page", Kind: "section", ID: it.section, Index: i,
			})
			c.Screen.DrawHLine(x, y+1, w, pal.Border, pal.Bg)
			y += 2
			section, task = it.section, ""
		}
		if it.record.Kind == "summary_report" && it.task != task && y+1 < bottom {
			c.Screen.DrawTruncated(x+1, y, w-2, "◆ Task: "+it.task, pal.Amber, pal.Bg, vt.AttrBold)
			y++
			task = it.task
		}
		line := newRow(c, x, y, w, it.record, c.Live && !p.inFilterBar() && i == cur, s)
		if it.record.Kind == "summary_report" {
			turn, about := p.reports.Newest(s.Epoch(), it.record, s.Records("turn"))
			line = line.saying(view.ReportTitle(s, it.record, turn, about, "focus", nil))
		}
		line.draw(it.section, s)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: x - 1, Y: y, W: w + 2, H: 1},
			Scope: "page", Kind: "row", ID: it.record.ID, Index: i,
		})
		rendered++
		y++
		if i == cur {
			y += c.Inset.Draw(it.record.Ref(), render.Rect{X: x, Y: y, W: w, H: c.Area.H - listTop - listBottom - headings})
		}
	}
	return y, rendered
}

func sectionColor(section string, pal render.Palette) vt.Color {
	switch {
	case section == input:
		return pal.Amber
	case section == services:
		return pal.Emerald
	case strings.HasPrefix(section, reports):
		return pal.Cyan
	}
	return pal.Blue
}

// row is one line of the list. The columns are placed from x and from right.
type row struct {
	screen  *render.Screen
	pal     render.Palette
	rec     domain.Record
	starred bool
	icon    string
	color   vt.Color
	bg      vt.Color
	x, y, w int
	right   int
	said    string // the title of a report's row, from the turn it is about
}

// saying is the row with the title that a report's row shows.
func (l row) saying(title string) row {
	l.said = title
	return l
}

func newRow(c page.Canvas, x, y, w int, rec domain.Record, selected bool, s page.Snapshot) row {
	pal, bg := c.Palette, c.Palette.Bg
	if selected {
		bg = pal.FocusBg
		c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: w + 2, H: 1}, ' ', pal.Text, bg, 0)
		c.Screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	c.Screen.MarkRecord(rec, render.Rect{X: x, Y: y, W: w, H: 1})
	starred := s.Starred(rec)
	icon, color := s.Style(rec.Kind)
	return row{
		screen: c.Screen, pal: pal, rec: rec, starred: starred, icon: icon, color: pal.SemanticColor(color), bg: bg,
		x: c.Screen.DrawStarGutter(x, y, starred, bg, pal), y: y, w: max(12, w-render.StarGutterWidth), right: x + w,
	}
}

func (l row) draw(section string, s page.Snapshot) {
	switch {
	case section == services:
		l.service(s)
	case section == input:
		l.question(s)
	case section == prompts:
		l.prompt(s)
	case section == tasks:
		l.task(s)
	case section == panes:
		l.pane(s)
	case strings.HasPrefix(section, reports):
		l.report(s)
	default:
		l.artifact(s)
	}
}

func (l row) drawIcon() {
	l.screen.DrawText(l.x, l.y, 2, l.icon, l.color, l.bg, vt.AttrBold)
}

// title draws the record's main text, highlighted when it is starred.
func (l row) title(dx, w int, text string, fg vt.Color, attr vt.Attr) {
	fg, attr = render.StarredText(l.starred, fg, attr, l.pal)
	l.screen.DrawTruncated(l.x+dx, l.y, w, text, fg, l.bg, attr)
}

// status draws a status in the last w cells.
func (l row) status(w int, status string, attr vt.Attr) {
	l.screen.DrawText(l.right-w, l.y, w, status, l.pal.SemanticColor(status), l.bg, attr)
}

func (l row) report(s page.Snapshot) {
	pal := l.pal
	dot, tag, tagColor, fg, attr := "●", "UNREAD", pal.Amber, pal.Text, vt.AttrBold
	if l.rec.BoolProp("read") {
		dot, tag, tagColor, fg, attr = "○", "READ", pal.Muted, pal.TextDim, 0
	}
	x := l.screen.DrawText(l.x, l.y, 2, dot, tagColor, l.bg, vt.AttrBold)
	x = l.screen.DrawText(x, l.y, 2, l.icon, l.color, l.bg, vt.AttrBold)

	var badges []string
	for _, b := range []struct {
		format string
		n      int
	}{
		{"%dt", l.rec.IntProp("turnCount")},
		{"▤%d", l.rec.IntProp("docCount")},
		{"↗%d", l.rec.IntProp("linkCount")},
		{"⚡%d svc", max(l.rec.IntProp("serviceCount"), len(servicesOf(l.rec.StringProp("paneId"), s)))},
	} {
		if b.n > 0 {
			badges = append(badges, fmt.Sprintf(b.format, b.n))
		}
	}
	meta := strings.Join(badges, " ")
	reserve := len(meta) + len(tag) + 4
	dotsRight := page.DrawRightDots(l.screen, x+11, l.right-reserve, l.y, l.rec, l.bg, pal, s)
	l.title(x+1-l.x, max(10, dotsRight-(x+1)), cmp.Or(l.said, l.rec.Title()), fg, attr)
	if meta != "" {
		l.screen.DrawText(l.right-reserve+1, l.y, len(meta), meta, pal.Cyan, l.bg, 0)
	}
	l.screen.DrawText(l.right-len(tag)-1, l.y, len(tag)+1, tag, tagColor, l.bg, vt.AttrBold)
}

func (l row) service(s page.Snapshot) {
	pal, pane := l.pal, l.rec.StringProp("paneId")
	l.screen.DrawText(l.x, l.y, 2, "⚡", pal.Emerald, l.bg, vt.AttrBold)
	l.screen.DrawTruncated(l.x+2, l.y, 20, cmp.Or(s.PaneTitle(pane), pane, "service"), pal.Cyan, l.bg, vt.AttrBold)
	dotsRight := page.DrawRightDots(l.screen, l.x+33, l.right-24, l.y, l.rec, l.bg, pal, s)
	l.title(23, max(10, dotsRight-(l.x+23)), cmp.Or(l.rec.StringProp("url"), l.rec.StringProp("command"), l.rec.Title()), pal.Text, 0)
	l.screen.DrawText(l.right-23, l.y, 23, "o open · x stop · X ask", pal.Emerald, l.bg, 0)
}

func (l row) question(s page.Snapshot) {
	pal := l.pal
	l.drawIcon()
	owner := cmp.Or(s.TaskTitle(l.rec.StringProp("taskId")), l.rec.StringProp("paneId"))
	l.screen.DrawTruncated(l.x+2, l.y, 22, owner, pal.Cyan, l.bg, vt.AttrBold)
	dotsRight := page.DrawRightDots(l.screen, l.x+35, l.right-19, l.y, l.rec, l.bg, pal, s)
	l.title(25, max(10, dotsRight-(l.x+25)), l.rec.Title(), pal.Text, 0)
	l.screen.DrawText(l.right-18, l.y, 18, "enter group · a Q", pal.Amber, l.bg, vt.AttrBold)
}

func (l row) prompt(s page.Snapshot) {
	l.drawIcon()
	owner := cmp.Or(s.TaskTitle(l.rec.StringProp("taskId")), s.PaneTitle(l.rec.StringProp("paneId")), "Unassigned")
	l.screen.DrawTruncated(l.x+2, l.y, 24, owner, l.pal.Accent, l.bg, vt.AttrBold)
	dotsRight := page.DrawRightDots(l.screen, l.x+37, l.right-14, l.y, l.rec, l.bg, l.pal, s)
	l.title(27, max(10, dotsRight-(l.x+27)), l.rec.StringProp("prompt"), l.pal.Text, 0)
	l.status(12, l.rec.StringProp("status"), vt.AttrBold)
}

func (l row) task(s page.Snapshot) {
	status := l.rec.StringProp("status")
	l.drawIcon()
	dotsRight := page.DrawRightDots(l.screen, l.x+13, l.right-16, l.y, l.rec, l.bg, l.pal, s)
	if width := max(10, dotsRight-(l.x+3)); status == "done" {
		l.screen.DrawTruncated(l.x+3, l.y, width, l.rec.Title(), l.pal.Muted, l.bg, 0)
	} else {
		l.title(3, width, l.rec.Title(), l.pal.Text, 0)
	}
	l.status(14, status, 0)
}

func (l row) pane(s page.Snapshot) {
	l.drawIcon()
	l.title(3, 24, domain.WaitingMark(l.rec)+l.rec.Title(), l.pal.Text, vt.AttrBold)
	about := l.rec.StringProp("harness")
	if task := s.TaskTitle(l.rec.StringProp("taskId")); task != "" {
		icon, _ := s.Style("task")
		about = icon + " " + task
	}
	dotsRight := page.DrawRightDots(l.screen, l.x+37, l.right-16, l.y, l.rec, l.bg, l.pal, s)
	l.screen.DrawTruncated(l.x+29, l.y, max(8, dotsRight-(l.x+29)), about, l.pal.Muted, l.bg, 0)
	l.status(14, l.rec.StringProp("runStatus"), vt.AttrBold)
}

func (l row) artifact(s page.Snapshot) {
	l.drawIcon()
	l.screen.DrawText(l.x+2, l.y, 12, l.rec.Kind, l.color, l.bg, vt.AttrBold)
	dotsRight := page.DrawRightDots(l.screen, l.x+25, l.right-21, l.y, l.rec, l.bg, l.pal, s)
	l.title(15, max(10, dotsRight-(l.x+15)), l.rec.Title(), l.pal.Text, 0)
	l.screen.DrawTruncated(l.right-20, l.y, 20, s.TaskTitle(l.rec.StringProp("taskId")), l.pal.Muted, l.bg, 0)
}
