package agents

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	sidebarW = 34
	pageSize = 4 // panes shown at once: the others wait in the dock
	// taskW is the width of the task text in the sidebar.
	taskW = sidebarW - 3 - render.StarGutterWidth - 2
)

// split divides the width into the terminals and the sidebar, which has no width when there
// is no room for it. It is false when the area is too small to draw.
func (p *Page) split(w, h int) (terminals, side int, ok bool) {
	if w >= 90 && !p.zoomed {
		side = sidebarW
	}
	return w - side, side, w >= 24 && h >= 8
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r := c.Area
	w, side, ok := p.split(r.W, r.H)
	if !ok {
		return
	}
	p.drawStrip(c, s)
	body := render.Rect{X: r.X, Y: r.Y + 1, W: w, H: r.H - 1}
	sideRect := render.Rect{X: r.X + w, Y: r.Y + 1, W: side, H: r.H - 1}
	panes := p.workspacePanes(s)
	c.Screen.AddHit(render.HitZone{
		Rect:  body,
		Scope: "page",
		Kind:  "region",
		ID:    "terminals",
	})
	if len(panes) == 0 {
		p.drawEmptySlot(c, body, 0, true, true)
		if page.NewActivePanes(s).Only() {
			c.Screen.DrawTruncated(body.X+3, body.Y+body.H-3, body.W-6, "No pane is active now. F a shows all panes again.", c.Palette.Amber, c.Palette.Bg, 0)
		}
		if side > 0 {
			p.drawEmptySidebar(c, sideRect)
		}
		return
	}

	layout, active, start, end := p.tiled(len(panes), s)
	stripMode := focusStripMode(s)
	showFocusStrip := p.shouldDrawFocusStrip(stripMode, layout, len(panes), body.H)
	if showFocusStrip {
		stripH := focusStripHeight(stripMode, len(panes), body.H)
		p.drawFocusStrip(c, render.Rect{X: body.X, Y: body.Y, W: body.W, H: stripH}, panes, active, stripMode, s)
		body.Y += stripH
		body.H -= stripH
	}
	if end-start < len(panes) && !showFocusStrip {
		body.H--
		p.drawDock(c, render.Rect{X: body.X, Y: body.Y + body.H, W: body.W, H: 1}, panes, start, end)
	}
	var sideDockKids []domain.Record
	if active < len(panes) && p.sideDockVisible(s) {
		sideDockKids = p.sideDockPanes(panes[active].Record.ID, s)
	}
	if dockH := sideDockHeight(len(sideDockKids), body.H); dockH > 0 {
		body.H -= dockH
		p.drawSideDock(c, render.Rect{X: body.X, Y: body.Y + body.H, W: body.W, H: dockH}, sideDockKids, s)
	}
	count := end - start
	showSlot := p.hasEmptySlot(len(panes), layout) && end == len(panes) && count < pageSize
	tileCount := count
	if showSlot {
		tileCount = count + 1
	}
	for _, t := range tiles(body, tileCount, active-start, layout) {
		idx := start + t.row
		if idx >= len(panes) {
			p.drawEmptySlot(c, t.rect, idx, idx == active, false)
			continue
		}
		p.drawPane(c, t.rect, panes[idx], idx, idx == active, s)
	}
	if side > 0 {
		if active >= len(panes) {
			p.drawEmptySidebar(c, sideRect)
		} else {
			p.drawSidebar(c, sideRect, panes[active], s)
		}
	}
}

// tiled is how n panes are laid out: which one is active, and which ones have a place.
func (p *Page) tiled(n int, s page.Snapshot) (layout string, active, start, end int) {
	layout = p.effectiveLayout(s)
	active, end = clamp(p.pane, p.slotCount(n, layout)), n
	if p.zoomed {
		layout, active = "focus", clamp(p.pane, n)
	}
	if n > pageSize && layout != "focus" {
		start = active - active%pageSize
		end = min(start+pageSize, n)
	}
	return layout, active, start, end
}

// InSight are the panes that have a place on the screen.
func (p *Page) InSight(s page.Snapshot) []domain.Record {
	panes := p.workspacePanes(s)
	if len(panes) == 0 {
		return nil
	}
	layout, active, start, end := p.tiled(len(panes), s)
	if layout == "focus" && active < end {
		start, end = active, active+1
	}
	out := make([]domain.Record, 0, end-start)
	for _, pane := range panes[start:end] {
		out = append(out, pane.Record)
	}
	return out
}

func (p *Page) drawEmptySlot(c page.Canvas, r render.Rect, slotIdx int, active, wholeScreen bool) {
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "empty_slot",
		Index: slotIdx,
	})
	pal := c.Palette
	focused := active && c.Live && !p.sidebar && !p.sideDockFocus
	border, headerBG := pal.Border, pal.Surface
	if focused {
		border, headerBG = pal.Focus, pal.FocusBg
	}
	c.Screen.DrawBox(r, border, pal.Bg, true)
	if focused {
		for y := r.Y + 1; y < r.Y+r.H-1; y++ {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		}
	}
	if r.W < 6 || r.H < 4 {
		return
	}
	c.Screen.FillRect(render.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: 1}, ' ', pal.Text, headerBG, 0)
	titleText := "+ New Terminal"
	if wholeScreen {
		titleText = "+ New Terminal (no panes here)"
	}
	x := c.Screen.DrawText(r.X+2, r.Y+1, 2, "▸", pal.Emerald, headerBG, vt.AttrBold)
	c.Screen.DrawTruncated(x, r.Y+1, r.W-5, titleText, pal.Text, headerBG, vt.AttrBold)

	cy := r.Y + max(3, r.H/2-1)
	cx := r.X + 3
	maxW := r.W - 6
	if maxW <= 0 {
		return
	}
	if focused {
		c.Screen.DrawTruncated(cx, cy, maxW, "↵ Enter   Start a new terminal and attach", pal.Text, pal.Bg, vt.AttrBold)
		if cy+2 < r.Y+r.H-1 {
			c.Screen.DrawTruncated(cx, cy+2, maxW, "n / s     Choose agent harness (claude · codex · agy · omp · shell)", pal.Muted, pal.Bg, 0)
		}
		if wholeScreen && cy+3 < r.Y+r.H-1 {
			c.Screen.DrawTruncated(cx, cy+3, maxW, "W         Show panes of a task", pal.Muted, pal.Bg, 0)
		}
	} else {
		c.Screen.DrawTruncated(cx, cy, maxW, "Empty slot — move here and press Enter to open a terminal", pal.Muted, pal.Bg, vt.AttrItalic)
		if cy+1 < r.Y+r.H-1 {
			c.Screen.DrawTruncated(cx, cy+1, maxW, "or press  n / s  to spawn an agent", pal.Muted, pal.Bg, 0)
		}
	}
}

func (p *Page) drawEmptySidebar(c page.Canvas, r render.Rect) {
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	c.Screen.DrawVLine(r.X, r.Y, r.H, pal.Border, pal.Surface)
	x, w := r.X+2, r.W-3
	c.Screen.DrawTruncated(x, r.Y+1, w, "NEW TERMINAL SLOT", pal.Emerald, pal.Surface, vt.AttrBold)
	c.Screen.DrawTruncated(x, r.Y+3, w, "enter  start shell & attach", pal.Text, pal.Surface, 0)
	c.Screen.DrawTruncated(x, r.Y+4, w, "n / s  pick agent harness", pal.Muted, pal.Surface, 0)
	c.Screen.DrawTruncated(x, r.Y+5, w, "W      show panes of a task", pal.Muted, pal.Surface, 0)
}

// drawStrip says whose panes are shown in the top line.
func (p *Page) drawStrip(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	label := "ALL PANES"
	if p.task != "" {
		label = "PANES OF ◆ " + s.TaskTitle(p.task)
	}
	x := c.Screen.DrawBadge(r.X+2, r.Y, r.X+r.W-2, label, pal.Bg, pal.Cyan, true) + 2
	if sc, ok := page.ActiveScope(s); ok {
		x = drawScopeBadge(c.Screen, x, r.Y, r.X+r.W-2, sc, pal) + 2
	}
	if page.NewActivePanes(s).Only() {
		x = c.Screen.DrawBadge(x, r.Y, r.X+r.W-2, "ONLY ACTIVE · "+page.ActivePanesWindow(s)+" (F a)", pal.Bg, pal.Emerald, true) + 2
	}
	if p.zoomed {
		x = c.Screen.DrawBadge(x, r.Y, r.X+r.W-2, "ZOOMED (z)", pal.Bg, pal.Amber, true) + 2
	}
	if kids := p.activeSideDockPanes(s); len(kids) > 0 && !p.sideDockVisible(s) {
		x = c.Screen.DrawBadge(x, r.Y, r.X+r.W-2, fmt.Sprintf("DOCK HIDDEN (%d · D)", len(kids)), pal.Bg, pal.Violet, true) + 2
	}
	c.Screen.DrawTruncated(x, r.Y, r.X+r.W-x-2, "W task panes · g a pick pane · F a active · N clean · z zoom · g l pick layout · g L cycle · ctrl+w l artifacts · D dock · s/n spawn · x stop", pal.Muted, pal.Surface, 0)
}

const settingProjectColors = "ui.project_colors"

func projectMarkOf(s page.Snapshot, pane page.Pane, pal render.Palette) page.ProjectMark {
	mark := page.ProjectMark{Title: "NO PROJECT", Color: pal.NoProject}
	if s == nil {
		return mark
	}
	mark = s.ProjectMark(pane.Record)
	if !mark.Assigned && pane.Task != "" && strings.TrimSpace(pane.Record.StringProp("taskId")) == "" {
		if taskMark := s.ProjectMark(domain.Record{Kind: "task", ID: pane.Task}); taskMark.Assigned {
			taskMark.Inherited = true
			mark = taskMark
		}
	}
	if mark.Color.IsDefault() {
		mark.Color = pal.NoProject
	}
	if mark.Title == "" && !mark.Assigned {
		mark.Title = "NO PROJECT"
	}
	return mark
}

func (p *Page) drawPane(c page.Canvas, r render.Rect, pane page.Pane, paneIdx int, active bool, s page.Snapshot) {
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "pane_slot",
		ID:    pane.Record.ID,
		Index: paneIdx,
	})
	pal := c.Palette
	focused := active && c.Live && !p.sidebar && !p.sideDockFocus
	useProjColors := s != nil && s.Flag(settingProjectColors, true)

	border, headerBG, headerFG := pal.Border, pal.Surface, pal.Text
	barFG := pal.Focus
	var mark page.ProjectMark
	if useProjColors {
		mark = projectMarkOf(s, pane, pal)
		border = mark.Color
		barFG = mark.Color
		if focused {
			headerBG = mark.Color
			headerFG = pal.Bg
		} else {
			headerBG = render.BlendColor(pal.Bg, mark.Color, 18, pal.Surface)
			headerFG = mark.Color
		}
	} else if focused {
		border, headerBG = pal.Focus, pal.FocusBg
	}

	bodyBG := pal.Bg
	if pane.Waiting.Themed {
		border, bodyBG = pane.Waiting.Mark, pane.Waiting.Bg
	}
	if focused && (useProjColors || pane.Edge.Shown()) {
		c.Screen.DrawHeavyBox(r, border, bodyBG, true)
	} else {
		c.Screen.DrawBox(r, border, bodyBG, true)
	}
	c.Screen.DrawEdge(r, pane.Edge) // before the colour of waiting messages; the focus keeps its bar and head
	drawWaiting(c, r, pane.Waiting, s)
	if focused {
		for y := r.Y + 1; y < r.Y+r.H-1; y++ {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: barFG, BG: bodyBG, Width: 1})
		}
	}

	x, y, maxX := r.X+2, r.Y+1, r.X+r.W-2
	if maxX > x {
		status := pane.Record.StringProp("runStatus")
		c.Screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1}, ' ', headerFG, headerBG, 0)
		glyphFG := pal.SemanticColor(status)
		badgeFG, badgeBG := pal.Bg, pal.SemanticColor(status)
		stageFG, stageBG := pal.Bg, pal.Cyan
		scrollFG, scrollBG := pal.Bg, pal.Amber
		taskFG := pal.Amber
		if useProjColors && focused {
			glyphFG = pal.Bg
			badgeFG, badgeBG = pal.SemanticColor(status), pal.Bg
			stageFG, stageBG = pal.Cyan, pal.Bg
			scrollFG, scrollBG = pal.Amber, pal.Bg
			taskFG = pal.Bg
		}
		leftMaxX := maxX
		if useProjColors {
			headerW := maxX - x
			projLabel := mark.Title
			minW := render.StringWidth(projLabel)
			if mark.Assigned {
				projLabel = "◈ " + mark.Title
				minW = 6
			}
			if headerW >= 22 {
				projW := min(render.StringWidth(projLabel), min(24, headerW/2))
				if projW >= minW {
					rightX := maxX - projW
					c.Screen.DrawTruncated(rightX, y, projW, projLabel, headerFG, headerBG, vt.AttrBold)
					leftMaxX = rightX - 1
				}
			}
		}
		x = c.Screen.DrawText(x, y, min(2, max(0, leftMaxX-x)), "▸", glyphFG, headerBG, vt.AttrBold)
		x = c.Screen.DrawTruncated(x, y, min(24, max(0, leftMaxX-x)), title(pane), headerFG, headerBG, vt.AttrBold) + 1
		if (status != "" || !useProjColors) && x < leftMaxX {
			x = c.Screen.DrawBadge(x, y, leftMaxX, status, badgeFG, badgeBG, true) + 1
		}
		if sl, ok := p.pipelineSlotFor(pane.Record.ID, s); ok && x < leftMaxX-8 {
			x = c.Screen.DrawBadge(x, y, leftMaxX, "STAGE "+sl.StageLabel(), stageFG, stageBG, true) + 1
		}
		if pane.Scrolled > 0 && x < leftMaxX-6 {
			x = c.Screen.DrawBadge(x, y, leftMaxX, fmt.Sprintf("SCROLL -%d/%d", pane.Scrolled, max(pane.Scrolled, pane.History)), scrollFG, scrollBG, true) + 1
		}
		if p.isNoiseFree(pane.Record.ID, s) && x < leftMaxX-7 {
			x = c.Screen.DrawTruncated(x, y, leftMaxX-x, "· clean", headerFG, headerBG, vt.AttrItalic) + 1
		}
		if pane.Task != "" && x < leftMaxX-8 {
			leftMaxX = page.DrawRightDots(c.Screen, x+10, leftMaxX, y, pane.Record, headerBG, pal, s)
			c.Screen.DrawTruncated(x, y, max(0, leftMaxX-x), "◆ "+s.TaskTitle(pane.Task), taskFG, headerBG, 0)
		} else {
			page.DrawRightDots(c.Screen, x+2, leftMaxX, y, pane.Record, headerBG, pal, s)
		}
		c.Screen.MarkRecord(pane.Record, render.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1})
	}
	if inner := (render.Rect{X: r.X + 1, Y: r.Y + 2, W: r.W - 2, H: r.H - 3}); inner.W >= 4 && inner.H >= 2 {
		if p.isNoiseFree(pane.Record.ID, s) {
			p.drawNoiseFree(c, inner, pane, paneIdx, focused, s)
		} else {
			c.Terminal(page.Terminal{Pane: pane.Record.ID, Area: inner, Focused: focused})
		}
	}
}

// drawDock lists the panes outside start to end.
func (p *Page) drawDock(c page.Canvas, r render.Rect, panes []page.Pane, start, end int) {
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Muted, pal.Surface, 0)
	x := c.Screen.DrawText(r.X+2, r.Y, 10, "DOCK: ", pal.Blue, pal.Surface, vt.AttrBold)
	for i, pane := range panes {
		if i >= start && i < end {
			continue
		}
		if x >= r.X+r.W-8 {
			break
		}
		startX := x
		x = c.Screen.DrawText(x, r.Y, 2, "●", pal.SemanticColor(pane.Record.StringProp("runStatus")), pal.Surface, vt.AttrBold)
		x = c.Screen.DrawTruncated(x, r.Y, 18, domain.WaitingMark(pane.Record)+title(pane)+"  ", pal.TextDim, pal.Surface, 0)
		if x > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: r.Y, W: x - startX, H: 1},
				Scope: "page",
				Kind:  "pane_slot",
				ID:    pane.Record.ID,
				Index: i,
			})
		}
	}
}

func title(pane page.Pane) string { return strings.TrimSpace(pane.Record.StringProp("title")) }

func (p *Page) drawSidebar(c page.Canvas, r render.Rect, pane page.Pane, s page.Snapshot) {
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "sidebar",
	})
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	c.Screen.DrawVLine(r.X, r.Y, r.H, pal.Border, pal.Surface)
	x, w := r.X+2, r.W-3
	if p.sidebar {
		for y := r.Y; y < r.Y+r.H; y++ {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
		}
		c.Screen.DrawBadge(x, r.Y+1, x+w, "PANE CONTEXT · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		c.Screen.DrawTruncated(x, r.Y+1, w, "PANE CONTEXT (ctrl+w l)", pal.Blue, pal.Surface, vt.AttrBold)
	}
	page.DrawInlineDots(c.Screen, x, r.Y+2, w, 1, pane.Record, pal.Surface, pal, s)
	p.drawArtifacts(c, r, pane, p.drawTask(c, r, pane.Task, s), s)
}

// drawTask returns how many lines the task's text takes.
func (p *Page) drawTask(c page.Canvas, r render.Rect, id string, s page.Snapshot) int {
	pal, x, y, w := c.Palette, r.X+2, r.Y+taskTop, r.W-3
	noteX, noteW := x+render.StarGutterWidth, w-render.StarGutterWidth
	c.Screen.DrawText(x, y-1, w, "ASSOCIATED TASK", pal.Amber, pal.Surface, vt.AttrBold)
	if id == "" {
		c.Screen.DrawTruncated(noteX, y, noteW, "No task linked (press A)", pal.Muted, pal.Surface, vt.AttrItalic)
		return 0
	}
	starred, subtasks := false, 0
	for t := range s.Records("task") {
		if t.ID == id {
			starred = s.Starred(t)
		}
		if t.StringProp("parentId") == id {
			subtasks++
		}
	}
	fg, attr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
	bg := pal.Surface
	if starred {
		bg = pal.SurfaceHi
	}
	lines, cut := taskLines(id, r.H, s)
	for i, line := range lines {
		if starred {
			c.Screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1}, ' ', fg, bg, 0)
		}
		gx := c.Screen.DrawStarGutter(x, y, starred && i == 0, bg, pal)
		if i == 0 {
			c.Screen.DrawText(gx, y, 2, "◆ ", pal.Amber, bg, vt.AttrBold)
		}
		if cut && i == len(lines)-1 {
			c.Screen.DrawTruncated(gx+2, y, taskW, line+"…", fg, bg, attr)
		} else {
			c.Screen.DrawText(gx+2, y, taskW, line, fg, bg, attr)
		}
		y++
	}
	if y < r.Y+r.H-3 {
		c.Screen.DrawTruncated(noteX, y, noteW, fmt.Sprintf("%d subtask(s) · A reassign", subtasks), pal.Muted, pal.Surface, 0)
	}
	return len(lines)
}

const taskTop = 4 // lines above the task's text in the sidebar

// taskLines wraps the task's text for a sidebar of height h. Cut means that the last line
// is not the end of the text.
func taskLines(id string, h int, s page.Snapshot) (lines []string, cut bool) {
	if id == "" {
		return nil, false
	}
	text := id
	for t := range s.Records("task") {
		if t.ID == id && t.TaskBody() != "" {
			text = t.TaskBody()
			break
		}
	}
	lines, _, _ = render.WrapCells(text, 0, taskW)
	if limit := max(2, (h-10)/2); len(lines) > limit {
		lines, cut = lines[:limit], true
	}
	if room := max(0, h-5-taskTop); len(lines) > room {
		lines, cut = lines[:room], false
	}
	return lines, cut
}

// artifactRows is the line of the artifacts' heading and of the first artifact, below a
// task of so many lines in a sidebar of height h.
func artifactRows(task, h int) (heading, first int) {
	heading = taskTop + task + 2
	first = heading
	if first < h-1 {
		first++
	}
	if first < h-1 {
		first += 2
	}
	return heading, first
}

func (p *Page) drawArtifacts(c page.Canvas, r render.Rect, pane page.Pane, task int, s page.Snapshot) {
	pal, x, w, bottom := c.Palette, r.X+2, r.W-3, r.Y+r.H-1
	arts := p.paneArtifacts(pane, s)
	heading, first := artifactRows(task, r.H)
	headingY, y := r.Y+heading, r.Y+first
	if headingY < bottom {
		c.Screen.DrawTruncated(x, headingY, w, fmt.Sprintf("CAPTURED ARTIFACTS (%d)", len(arts)), pal.Emerald, pal.Surface, vt.AttrBold)
	}
	if headingY+1 < bottom {
		c.Screen.DrawTruncated(x, headingY+1, w, "a answer · o open · D diff · c copy · * star", pal.Muted, pal.Surface, 0)
	}
	if len(arts) == 0 {
		if y < bottom {
			c.Screen.DrawTruncated(x, y, w, "PRs, links, docs, snippets & questions emitted by this pane appear here.", pal.Muted, pal.Surface, vt.AttrItalic)
		}
		return
	}

	start, rendered := p.artifacts.Top(), 0
	for i := start; i < len(arts) && y < bottom; i++ {
		rec := arts[i]
		selected := p.sidebar && i == clamp(p.artifact, len(arts))
		starred := s.Starred(rec)
		bg := pal.Surface
		if selected {
			bg = pal.FocusBg
		} else if starred {
			bg = pal.SurfaceHi
		}
		if selected || starred {
			c.Screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1}, ' ', pal.Text, bg, 0)
		}
		if selected {
			c.Screen.SetCell(r.X+1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		gx := c.Screen.DrawStarGutter(x, y, starred, bg, pal)
		icon, color := s.Style(rec.Kind)
		c.Screen.DrawText(gx, y, 2, icon, pal.SemanticColor(color), bg, vt.AttrBold)
		fg, attr := render.StarredText(starred, pal.Text, 0, pal)
		c.Screen.DrawTruncated(gx+2, y, w-render.StarGutterWidth-2, rec.Title(), fg, bg, attr)
		c.Screen.MarkRecord(rec, render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1})
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1},
			Scope: "page",
			Kind:  "artifact",
			ID:    rec.ID,
			Index: i,
		})
		y++
		rendered++
	}
	c.Screen.DrawScrollBadge(r.X+r.W-1, headingY, start, rendered, len(arts), pal, pal.Surface)
}

func scopeChipColor(sc domain.ScopeSpec, pal render.Palette) vt.Color {
	col := pal.SemanticColor(sc.Color)
	if sc.Color == "" || col == pal.TextDim || col == pal.Focus || col == pal.FocusBg {
		col = pal.Violet
	}
	if col == pal.Focus || col == pal.FocusBg {
		col = pal.Cyan
	}
	return col
}

func drawScopeBadge(scr *render.Screen, x, y, maxX int, sc domain.ScopeSpec, pal render.Palette) int {
	icon := sc.Icon
	if icon == "" {
		icon = domain.DefaultScopeIcon
	}
	title := render.Truncate(sc.Title, 20)
	if title == "" {
		title = sc.ID
	}
	return scr.DrawBadge(x, y, maxX, icon+" "+title, pal.Bg, scopeChipColor(sc, pal), true)
}
