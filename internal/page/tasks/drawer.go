package tasks

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// The lanes layout (ui.tasks_layout = "lanes") gives the task list the whole page and
// shows the hub as a drawer over its right part. The split layout keeps them side by side.

const (
	minDrawerPageW = 30 // the narrowest page that still opens the drawer
	minDrawerW     = 40
)

func (p *Page) lanesLayout(s page.Snapshot) bool {
	return !p.modal && !strings.EqualFold(settingText(s, "ui.tasks_layout"), "split")
}

// openDrawer opens the drawer of the lanes layout. It is false when the page has none or
// is too small to show it.
func (p *Page) openDrawer(s page.Snapshot) bool {
	if !p.lanesLayout(s) {
		return false
	}
	p.drawerOpen = true
	return p.canSplit(s)
}

func (p *Page) closeDrawer() {
	p.drawerOpen = false
	p.hubFocus = false
	p.paneFilterFocus = false
}

// enterDrawer opens the drawer and moves the focus into it.
func (p *Page) enterDrawer(s page.Snapshot) []page.Effect {
	if !p.openDrawer(s) {
		p.drawerOpen = false
		return []page.Effect{page.Status{Text: "No room for the task drawer (widen the terminal)"}}
	}
	p.hubFocus = true
	p.dockFocus = false
	p.paneFilterFocus = false
	return []page.Effect{page.Status{Text: "Task drawer · esc close · ctrl+w h list · -/+ width"}}
}

// resizeDrawer moves the edge between list and hub by steps of five percent. The setting
// holds the share of the list, so the drawer of the lanes layout grows as it shrinks.
func (p *Page) resizeDrawer(grow bool, n int, s page.Snapshot) []page.Effect {
	lanes := p.lanesLayout(s)
	delta := -5
	if grow != lanes {
		delta = 5
	}
	next := clampTasksDrawerPct(tasksDrawerWidthPct(s) + delta*max(1, n))
	shown := next
	if lanes {
		shown = 100 - next
	}
	return []page.Effect{
		page.Patch{
			Ref:    domain.Ref{Kind: "setting", ID: "ui.tasks_drawer_width_pct"},
			Props:  map[string]any{"value": next},
			Status: true,
		},
		page.Status{Text: fmt.Sprintf("Tasks drawer width: %d%% (-/+ resize)", shown)},
	}
}

// drawerWidth is how many of w cells the open drawer covers.
func drawerWidth(w int, s page.Snapshot) int {
	return min(w, max(minDrawerW, w*(100-tasksDrawerWidthPct(s))/100))
}

// frame is where the parts of the Tasks page are, for one size of it. It is plain data.
type frame struct {
	list    render.Rect // the task rows
	hub     render.Rect
	dock    render.Rect
	dots    render.Rect // the dots of the focused task, under the list
	header  bool        // the row above list names the columns
	hasHub  bool
	overlay bool // the hub is a drawer over the list
}

// bodyOf is area without its header: the row of the views and, when shown, the Today tabs.
// All that depends on the height of the body asks here, so that drawing and input agree.
func (p *Page) bodyOf(area render.Rect, s page.Snapshot) render.Rect {
	header := 1
	if p.showTodayTabs(area.H, s) {
		header = 2
	}
	return render.Rect{X: area.X, Y: area.Y + header, W: area.W, H: max(1, area.H-header)}
}

// mainBody is the body of the page as it was last laid out. MainSize counts the rows around
// the page too, so it only stands in until the first layout.
func (p *Page) mainBody(s page.Snapshot) render.Rect {
	area := p.area
	if area.H <= 0 {
		area.W, area.H, _ = s.MainSize()
	}
	return p.bodyOf(area, s)
}

// frameOf lays out area, which begins with the row of the views. focused is the task whose
// dots go under the list when no hub shows them.
func (p *Page) frameOf(area render.Rect, focused domain.Record, s page.Snapshot) frame {
	body := p.bodyOf(area, s)
	dockH := p.activePanesDockHeight(body.H, s)
	bodyH := max(1, body.H-dockH)
	f := frame{
		list:   render.Rect{X: body.X, Y: body.Y, W: body.W, H: bodyH},
		dock:   render.Rect{X: body.X, Y: body.Y + bodyH, W: body.W, H: dockH},
		hasHub: p.canSplit(s),
	}
	if !p.lanesLayout(s) {
		if f.hasHub {
			left := tasksSplitWidth(body.W, s)
			f.hub = render.Rect{X: body.X + left, Y: body.Y, W: body.W - left, H: bodyH}
			f.list.W = left
		}
		return f
	}
	f.overlay = true
	if f.hasHub {
		dw := drawerWidth(body.W, s)
		f.hub = render.Rect{X: body.X + body.W - dw, Y: body.Y, W: dw, H: bodyH}
	}
	if f.header = bodyH >= 3; f.header {
		f.list.Y++
		f.list.H--
	}
	if rows := inlineDotRows(focused, s); !f.hasHub && focused.ID != "" && rows > 0 && f.list.H > rows+3 {
		f.list.H -= rows
		f.dots = render.Rect{X: f.list.X, Y: f.list.Y + f.list.H, W: f.list.W, H: rows}
	}
	return f
}

// focusedTask is the task under the cursor of tasks, or none.
func (p *Page) focusedTask(tasks []domain.Record) domain.Record {
	if len(tasks) == 0 {
		return domain.Record{}
	}
	return tasks[p.b.at(len(tasks))]
}

// drawerBodyLines is the whole text of a task for the drawer, wrapped to w cells. A short
// task that its title row shows in full has none.
func drawerBodyLines(t domain.Record, pills refpill.Set, w int) []string {
	title := strings.TrimSpace(t.StringProp("title"))
	text := strings.TrimSpace(t.StringProp("body"))
	if text == "" {
		if runewidth.StringWidth(pills.Show(title)) <= w && !strings.Contains(title, "\n") {
			return nil
		}
		text = title
	}
	wrapped := refpill.Carry(wrapText(pills.Show(text), w))
	for i, ln := range wrapped {
		wrapped[i] = strings.TrimRight(ln, " ")
	}
	return wrapped
}

// drawerBodyLinesWithNotes returns the whole text of a task (and optionally its notes)
// for the drawer, wrapped to w cells.
func drawerBodyLinesWithNotes(t domain.Record, pills refpill.Set, w int, includeNotes bool) []string {
	wrapped := drawerBodyLines(t, pills, w)
	if !includeNotes {
		return wrapped
	}
	notes := strings.TrimSpace(t.StringProp("notes"))
	if notes == "" {
		return wrapped
	}
	noteLines := wrapText(notes, max(1, w))
	if len(noteLines) == 0 {
		return wrapped
	}
	if len(wrapped) > 0 {
		wrapped = append(wrapped, "")
	}
	wrapped = append(wrapped, notesGutterGlyph+" Notes:")
	for _, ln := range noteLines {
		wrapped = append(wrapped, strings.TrimRight(ln, " "))
	}
	return wrapped
}

// drawerHead puts the head of the drawer into lay: a title row, a row of chips and the
// body from line skip on. The tabs and at least three rows of the list stay below it, so a
// long body is scrolled, never cut short.
func drawerHead(lay hubLayout, top int, t domain.Record, skip int, includeNotes bool) hubLayout {
	lay.drawer = true
	lay.body = drawerBodyLinesWithNotes(t, lay.pills, lay.w, includeNotes)
	above := max(1, lay.composer.above()-top)
	head, gap := 2, 1
	room := above - head - 2*gap - 2 - 3
	if room < 1 {
		gap = 0
		room = above - head - 2 - 1
	}
	room = max(0, room)
	if len(lay.body) == 0 {
		lay.tabY = top + head + gap
		return lay
	}
	lay.bodyMax = max(0, len(lay.body)-room)
	lay.bodyTop = min(max(0, skip), lay.bodyMax)
	lay.bodyShown = min(len(lay.body)-lay.bodyTop, room)
	lay.bodyGap = gap
	lay.tabY = top + head + lay.bodyShown
	if lay.bodyShown > 0 {
		lay.tabY += 2 * gap
	}
	return lay
}

// drawerSkip is how many lines of the body of task id are scrolled away.
func (p *Page) drawerSkip(id string) int {
	if p.drawerTask != id {
		return 0
	}
	return p.drawerTop
}

// drawerSkipMax is how far the body of t scrolls in the drawer as it was last laid out.
func (p *Page) drawerSkipMax(t domain.Record, s page.Snapshot) int {
	if !p.lanesLayout(s) {
		return 0
	}
	lay, _ := p.hubMetrics(p.hubRect, t, 1, s)
	return lay.bodyMax
}

// selectInDrawer moves the cursor of the drawer to at. Its first positions scroll the body
// and the others are the rows of the open tab, so j and k walk through all of it.
func (p *Page) selectInDrawer(t domain.Record, at, rows int, s page.Snapshot) {
	most := p.drawerSkipMax(t, s)
	p.drawerTask = t.ID
	p.drawerTop = min(max(0, at), most)
	p.focusHubRow(clamp(at-most, rows))
}

// drawerCursor is where the cursor of the drawer is among its positions: see selectInDrawer.
func (p *Page) drawerCursor(t domain.Record, hubAt int, s page.Snapshot) (at, most int) {
	most = p.drawerSkipMax(t, s)
	if hubAt == 0 {
		return min(p.drawerSkip(t.ID), most), most
	}
	return most + hubAt, most
}

// projectMarkOf is the one place the Tasks page asks which project a task is in: its
// own, the one it inherits, or none.
func projectMarkOf(t domain.Record, s page.Snapshot) page.ProjectMark { return s.ProjectMark(t) }

// drawDrawerHead draws what drawerHead laid out.
func (p *Page) drawDrawerHead(c page.Canvas, lay hubLayout, y int, t domain.Record, s page.Snapshot) {
	pal, x, w, maxX := c.Palette, lay.x, lay.w, lay.x+lay.w
	title := lay.pills.Show(cmp.Or(firstLine(t.StringProp("title")), "(empty task)"))
	lay.pills.Draw(c.Screen, x, y, w, title, refpill.Look{FG: pal.Text, BG: pal.Bg, Attrs: vt.AttrBold, Live: true, Cut: true, Scope: "page"}, pal)

	cx := x
	if status := t.StringProp("status"); status != "" {
		fg, bg := pal.Bg, pal.StatusColor(status)
		if status == "todo" {
			fg, bg = pal.Text, pal.SurfaceHi
		}
		cx = c.Screen.DrawBadge(cx, y+1, maxX, status, fg, bg, true) + 1
	}
	if prio := t.StringProp("priority"); prio != "" && cx < maxX-2 {
		fg, bg := pal.SemanticColor(prio), pal.SurfaceHi
		if prio == "p0" || prio == "p1" {
			fg, bg = pal.Bg, pal.SemanticColor(prio)
		}
		cx = c.Screen.DrawBadge(cx, y+1, maxX, prio, fg, bg, true) + 1
	}
	if mark := projectMarkOf(t, s); cx < maxX-4 {
		if cx > x {
			cx++
		}
		if !mark.Assigned {
			cx = c.Screen.DrawBadge(cx, y+1, maxX, mark.Title, pal.Bg, mark.Color, true) + 1
		} else {
			cx = c.Screen.DrawTruncated(cx, y+1, maxX-cx, "◆ "+mark.Title, mark.Color, pal.Bg, vt.AttrBold)
			if mark.Inherited && cx+2 < maxX {
				cx = c.Screen.DrawTruncated(cx+1, y+1, maxX-cx-1, "(from its parent)", pal.Muted, pal.Bg, 0)
			}
			cx++
		}
	}
	if todayViewsEnabled(s) && cx < maxX-4 {
		date := cmp.Or(p.todayDate, todayISO(s))
		mem := domain.TaskTodayMembership(t, date, p.days.of(s, date), s.Now().Local().Location())
		if lbl := mem.AssignedLabel(); lbl != "" && cx < maxX-4 {
			cx = c.Screen.DrawBadge(cx, y+1, maxX, "☀ "+lbl, pal.Bg, pal.Amber, true) + 1
		}
		if lbl := mem.ActivityLabel(); lbl != "" && cx < maxX-4 {
			c.Screen.DrawBadge(cx, y+1, maxX, "✎ "+lbl, pal.Bg, pal.Cyan, true)
		}
	}
	if lay.bodyShown == 0 {
		return
	}
	by := y + 2 + lay.bodyGap
	if lay.bodyTop > 0 && lay.bodyGap > 0 {
		c.Screen.DrawTruncated(x, by-1, w, fmt.Sprintf("↑ %d lines above", lay.bodyTop), pal.Muted, pal.Bg, vt.AttrItalic)
	}
	for i := range lay.bodyShown {
		lay.pills.Draw(c.Screen, x, by+i, w, lay.body[lay.bodyTop+i], refpill.Look{FG: pal.Text, BG: pal.Bg, Live: true, Cut: true, Scope: "page"}, pal)
	}
	if more := len(lay.body) - lay.bodyTop - lay.bodyShown; more > 0 && lay.bodyGap > 0 {
		c.Screen.DrawTruncated(x, by+lay.bodyShown, w, fmt.Sprintf("↓ %d more lines · j scrolls", more), pal.Muted, pal.Bg, vt.AttrItalic)
	}
}

// drawHubEdge draws the left edge of the hub. A drawer first clears the list under it.
func (p *Page) drawHubEdge(c page.Canvas, r render.Rect, border vt.Color, s page.Snapshot) {
	if p.lanesLayout(s) {
		c.Screen.FillRect(r, ' ', c.Palette.Text, c.Palette.Bg, 0)
		if border == c.Palette.Border {
			border = c.Palette.Cyan
		}
	}
	c.Screen.DrawVLine(r.X, r.Y, r.H, border, c.Palette.Bg)
}
