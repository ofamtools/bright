package app

import (
	"fmt"
	"strings"

	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/vt"
)

// drawAgentsPage renders simultaneous multi-agent live VT100 PTY terminals with:
//   - Task-scoped workspaces (zero browser tabs!)
//   - Instant fullscreen zoom (`z`) + tiled grid/columns/stack (`g L`)
//   - Interactive Pane Context & Artifacts Sidebar (associated task + captured questions, PRs, docs, links, snippets!)
func (a *App) drawAgentsPage(r render.Rect, pal render.Palette) {
	if r.W < 24 || r.H < 8 {
		return
	}

	// Top Workspace Strip (row r.Y)
	a.screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	wsLabel := "All Workspaces"
	if a.ui.agentWorkspaceTask != "" {
		wsLabel = "◆ " + a.taskTitleByID(a.ui.agentWorkspaceTask)
	}
	wx := r.X + 2
	wx = a.screen.DrawBadge(wx, r.Y, r.X+r.W-2, "WORKSPACE: "+wsLabel, pal.Bg, pal.Cyan, true) + 2
	if a.ui.agentZoom {
		wx = a.screen.DrawBadge(wx, r.Y, r.X+r.W-2, "ZOOMED (z)", pal.Bg, pal.Amber, true) + 2
	}
	a.screen.DrawTruncated(wx, r.Y, r.X+r.W-wx-2, "W workspace · g a pick pane · z zoom · g l pick layout · g L cycle · ctrl+w l artifacts · s/n spawn · x stop", pal.Muted, pal.Surface, 0)

	body := render.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: r.H - 1}
	panes := a.visibleWorkspacePanes()
	if len(panes) == 0 {
		a.screen.DrawText(body.X+4, body.Y+2, body.W-8, "No active agent panes in this workspace.", pal.Text, pal.Bg, vt.AttrBold)
		a.screen.DrawText(body.X+4, body.Y+4, body.W-8, "Press  n  to spawn claude/codex/antigravity/omp/shell, or  W  to switch workspace.", pal.Muted, pal.Bg, 0)
		return
	}

	activeIdx := clampIdx(a.ui.agentIdx, len(panes))
	activePane := panes[activeIdx]

	// Reserve interactive Pane Context & Artifacts Sidebar on the right when room permits
	ctxW := 0
	if body.W >= 90 && !a.ui.agentZoom {
		ctxW = 34
		body.W -= ctxW
	}

	// If more than 4 panes exist in this workspace, reserve 1 bottom dock row for parked panes
	displayPanes := panes
	parked := []mux.PaneInfo(nil)
	if len(panes) > 4 && !a.ui.agentZoom && a.ui.muxLayout != "focus" {
		body.H--
		start := activeIdx - (activeIdx % 4)
		end := start + 4
		if end > len(panes) {
			end = len(panes)
		}
		displayPanes = panes[start:end]
		for i, p := range panes {
			if i < start || i >= end {
				parked = append(parked, p)
			}
		}
		activeIdx = activeIdx - start
	}

	layout := a.ui.muxLayout
	if a.ui.agentZoom {
		layout = "focus"
	}
	tiles := computePaneTiles(body, len(displayPanes), activeIdx, layout)

	for _, t := range tiles {
		p := displayPanes[t.paneIdx]
		focused := !a.ui.tasksDrawerFocus && !a.ui.agentContextFocus && t.paneIdx == activeIdx
		borderCol := pal.Border
		headerBG := pal.Surface
		if focused {
			borderCol = pal.Focus
			headerBG = pal.FocusBg
		}

		a.screen.DrawBox(t.rect, borderCol, pal.Bg, true)
		if focused {
			for ry := t.rect.Y + 1; ry < t.rect.Y+t.rect.H-1; ry++ {
				a.screen.SetCell(t.rect.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
			}
		}

		hx := t.rect.X + 2
		maxX := t.rect.X + t.rect.W - 2
		if maxX > hx {
			a.screen.FillRect(render.Rect{X: t.rect.X + 1, Y: t.rect.Y + 1, W: t.rect.W - 2, H: 1}, ' ', pal.Text, headerBG, 0)
			hx = a.screen.DrawText(hx, t.rect.Y+1, 2, "▸", pal.SemanticColor(p.Status), headerBG, vt.AttrBold)
			hx = a.screen.DrawTruncated(hx, t.rect.Y+1, 24, p.Title, pal.Text, headerBG, vt.AttrBold) + 1
			hx = a.screen.DrawBadge(hx, t.rect.Y+1, maxX, p.Status, pal.Bg, pal.SemanticColor(p.Status), true) + 1
			if p.TaskID != "" && hx < maxX-8 {
				a.screen.DrawTruncated(hx, t.rect.Y+1, maxX-hx, "◆ "+a.taskTitleByID(p.TaskID), pal.Amber, headerBG, 0)
			}
		}

		inner := render.Rect{
			X: t.rect.X + 1,
			Y: t.rect.Y + 2,
			W: t.rect.W - 2,
			H: t.rect.H - 3,
		}
		if inner.W >= 4 && inner.H >= 2 {
			_ = a.mux.Resize(p.ID, inner.W, inner.H)
			if snap, err := a.mux.SnapshotCells(p.ID, nil); err == nil {
				showCur := focused && a.ui.majorMode == "terminal"
				a.screen.BlitVT(inner, snap, pal.Text, pal.Bg, showCur)
				if showCur && snap.CursorVisible {
					a.screen.SetCursor(inner.X+snap.CursorX, inner.Y+snap.CursorY, true)
				}
			}
		}
	}

	// Parked panes live-status dock (when >4 panes exist)
	if len(parked) > 0 {
		dy := body.Y + body.H
		a.screen.FillRect(render.Rect{X: body.X, Y: dy, W: body.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
		dx := a.screen.DrawText(body.X+2, dy, 10, "DOCK: ", pal.Blue, pal.Surface, vt.AttrBold)
		for _, pk := range parked {
			if dx >= body.X+body.W-8 {
				break
			}
			dx = a.screen.DrawText(dx, dy, 2, "●", pal.SemanticColor(pk.Status), pal.Surface, vt.AttrBold)
			dx = a.screen.DrawTruncated(dx, dy, 18, pk.Title+"  ", pal.TextDim, pal.Surface, 0)
		}
	}

	// Interactive Pane Context & Artifacts Sidebar!
	if ctxW > 0 {
		a.drawPaneContextSidebar(render.Rect{X: body.X + body.W, Y: r.Y + 1, W: ctxW, H: r.H - 1}, activePane, pal)
	}
}

func (a *App) drawPaneContextSidebar(r render.Rect, pane mux.PaneInfo, pal render.Palette) {
	a.screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	borderCol := pal.Border
	a.screen.DrawVLine(r.X, r.Y, r.H, borderCol, pal.Surface)
	if a.ui.agentContextFocus {
		for ry := r.Y; ry < r.Y+r.H; ry++ {
			a.screen.SetCell(r.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
		}
	}
	x := r.X + 2
	w := r.W - 3
	y := r.Y + 1

	if a.ui.agentContextFocus {
		a.screen.DrawBadge(x, y, x+w, "PANE CONTEXT · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		a.screen.DrawTruncated(x, y, w, "PANE CONTEXT (ctrl+w l)", pal.Blue, pal.Surface, vt.AttrBold)
	}
	y += 2

	// 1. Associated Task + Subtask count
	a.screen.DrawText(x, y, w, "ASSOCIATED TASK", pal.Amber, pal.Surface, vt.AttrBold)
	y++
	if pane.TaskID != "" {
		a.screen.DrawTruncated(x, y, w, "◆ "+a.taskTitleByID(pane.TaskID), pal.Text, pal.Surface, vt.AttrBold)
		y++
		subCnt := 0
		for _, t := range a.ui.cache.tasks {
			if t.StringProp("parentId") == pane.TaskID {
				subCnt++
			}
		}
		a.screen.DrawTruncated(x, y, w, fmt.Sprintf("%d subtask(s) · A reassign", subCnt), pal.Muted, pal.Surface, 0)
	} else {
		a.screen.DrawTruncated(x, y, w, "No task linked (press A)", pal.Muted, pal.Surface, vt.AttrItalic)
	}
	y += 2

	// 2. Interactive Captured Artifacts (Questions, PRs, Docs, Links, Snippets)
	arts := a.artifactsForPaneOrTask(pane.ID, pane.TaskID)
	a.screen.DrawTruncated(x, y, w, fmt.Sprintf("CAPTURED ARTIFACTS (%d)", len(arts)), pal.Emerald, pal.Surface, vt.AttrBold)
	y++
	a.screen.DrawTruncated(x, y, w, "a answer · o open · D diff · c copy", pal.Muted, pal.Surface, 0)
	y += 2

	if len(arts) == 0 {
		a.screen.DrawTruncated(x, y, w, "PRs, links, docs, snippets & questions emitted by this pane appear here.", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	cur := clampIdx(a.ui.agentContextIdx, len(arts))
	avail := (r.Y + r.H - 1) - y
	start := a.computeScrollWindow("agent_context", cur, len(arts), avail)
	rendered := 0
	for i := start; i < len(arts); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := arts[i]
		selected := a.ui.agentContextFocus && i == cur
		bg := pal.Surface
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(r.X+1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		glyph, col, _ := a.nounStyle(rec.Kind, pal)
		a.screen.DrawText(x, y, 2, glyph, col, bg, vt.AttrBold)
		a.screen.DrawTruncated(x+2, y, w-2, rec.Title(), pal.Text, bg, 0)
		y++
		rendered++
	}
	a.drawScrollBadge(r.X+r.W-1, r.Y+7, start, rendered, len(arts), pal, pal.Surface)
}

type paneTile struct {
	paneIdx int
	rect    render.Rect
}

func computePaneTiles(r render.Rect, count, activeIdx int, layout string) []paneTile {
	if count <= 0 {
		return nil
	}
	if count == 1 || layout == "focus" {
		return []paneTile{{paneIdx: activeIdx, rect: r}}
	}
	switch layout {
	case "columns":
		w := r.W / count
		out := make([]paneTile, count)
		for i := 0; i < count; i++ {
			tw := w
			if i == count-1 {
				tw = r.W - i*w
			}
			out[i] = paneTile{paneIdx: i, rect: render.Rect{X: r.X + i*w, Y: r.Y, W: tw, H: r.H}}
		}
		return out

	case "stack":
		leftW := (r.W * 55) / 100
		rightW := r.W - leftW
		out := []paneTile{{paneIdx: activeIdx, rect: render.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}}}
		others := make([]int, 0, count-1)
		for i := 0; i < count; i++ {
			if i != activeIdx {
				others = append(others, i)
			}
		}
		rowH := r.H / len(others)
		for idx, pi := range others {
			th := rowH
			if idx == len(others)-1 {
				th = r.H - idx*rowH
			}
			out = append(out, paneTile{paneIdx: pi, rect: render.Rect{X: r.X + leftW, Y: r.Y + idx*rowH, W: rightW, H: th}})
		}
		return out

	default:
		cols := 2
		rows := (count + cols - 1) / cols
		cellW := r.W / cols
		cellH := r.H / rows
		out := make([]paneTile, 0, count)
		for i := 0; i < count; i++ {
			col := i % cols
			row := i / cols
			tw := cellW
			if col == cols-1 {
				tw = r.W - col*cellW
			}
			th := cellH
			if row == rows-1 {
				th = r.H - row*cellH
			}
			out = append(out, paneTile{
				paneIdx: i,
				rect:    render.Rect{X: r.X + col*cellW, Y: r.Y + row*cellH, W: tw, H: th},
			})
		}
		return out
	}
}

// drawTasksPage renders the hierarchical tree/outliner of tasks & subtasks wired to agents & pipelines.
func (a *App) drawTasksPage(r render.Rect, pal render.Palette) {
	if r.W < 24 || r.H < 8 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	a.screen.DrawTruncated(padX, y, contentW, fmt.Sprintf("Tasks Outliner (%d)   i/enter edit · o/O new · c subtask · >/< indent · a dispatch (+subtasks) · p pipeline · d del", len(a.ui.cache.tasks)), pal.Text, pal.Bg, vt.AttrBold)
	y += 2

	panes := a.mux.List()
	panesByTask := map[string]int{}
	for _, p := range panes {
		if p.TaskID != "" {
			panesByTask[p.TaskID]++
		}
	}

	tasks := a.ui.cache.tasks
	curIdx := clampIdx(a.ui.taskIdx, len(tasks))
	avail := (r.Y + r.H - 1) - y
	dotRows := 0
	if !a.ui.tasksDrawerFocus && len(tasks) > 0 {
		dotRows = a.inlineDotRows(tasks[curIdx])
	}
	start := a.computeVariableScrollWindow("tasks_page", curIdx, len(tasks), avail-dotRows, func(i, st int) int {
		lvl := tasks[i].IntProp("level")
		if lvl < 1 {
			lvl = 1
		}
		if lvl == 1 && i > st {
			return 2
		}
		return 1
	})
	rendered := 0
	for i := start; i < len(tasks); i++ {
		tk := tasks[i]
		level := tk.IntProp("level")
		if level < 1 {
			level = 1
		}
		if level == 1 && i > start {
			y++
		}
		if y >= r.Y+r.H-1 {
			break
		}
		rendered++

		selected := !a.ui.tasksDrawerFocus && i == curIdx
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		indent := (level - 1) * 3
		glyph, levelCol, _ := a.nounStyle("task", pal)
		if level == 2 {
			levelCol = pal.Blue
		} else if level >= 3 {
			levelCol = pal.Emerald
		}
		status := tk.StringProp("status")
		titleFG := pal.Text
		var attrs vt.Attr
		if level == 1 {
			attrs = vt.AttrBold
		}
		if status == "done" {
			titleFG = pal.Muted
			attrs = vt.AttrDim
			glyph = "✓"
		} else if status == "in_progress" {
			glyph = "●"
		}

		x := padX + indent
		x = a.screen.DrawText(x, y, 2, glyph, levelCol, bg, vt.AttrBold)

		titleX := x + 1
		titleW := contentW - indent - 33
		if titleW < 12 {
			titleW = 12
		}
		if a.ui.taskEditing && a.ui.taskEditID == tk.ID && !a.ui.tasksDrawerFocus {
			val := a.ui.taskEditBuf.String()
			a.screen.DrawTruncated(titleX, y, titleW, val, pal.Emerald, bg, vt.AttrBold)
			a.screen.SetCursor(titleX+min(a.ui.taskEditBuf.Cursor(), titleW-1), y, true)
		} else {
			title := tk.StringProp("title")
			if title == "" {
				title = "(empty task)"
				titleFG = pal.Muted
				attrs = vt.AttrItalic
			}
			a.screen.DrawTruncated(titleX, y, titleW, title, titleFG, bg, attrs)
		}

		rx := padX + contentW - 32
		if tags := tk.Tags(); len(tags) > 0 && rx > titleX+18 {
			chipStart := max(titleX+18, rx-22)
			a.drawTagChips(chipStart, y, rx-1, tags, pal)
		}
		a.screen.DrawText(rx, y, 5, tk.StringProp("priority"), pal.SemanticColor(tk.StringProp("priority")), bg, vt.AttrBold)
		arts := a.artifactsForPaneOrTask("", tk.ID)
		if len(arts) > 0 {
			a.screen.DrawText(rx+5, y, 12, fmt.Sprintf("▤%d art", len(arts)), pal.Emerald, bg, 0)
		} else {
			a.screen.DrawText(rx+5, y, 12, tk.StringProp("harness"), pal.Accent, bg, 0)
		}
		if cnt := panesByTask[tk.ID]; cnt > 0 {
			a.screen.DrawBadge(rx+17, y, rx+25, fmt.Sprintf("%dpty", cnt), pal.Bg, pal.Cyan, true)
		}
		a.screen.DrawText(padX+contentW-12, y, 12, status, pal.SemanticColor(status), bg, vt.AttrBold)
		y++
		if selected {
			a.drawInlineDots(padX+2, y, contentW-2, dotRows, tk, pal.Bg, pal)
			y += dotRows
		}
	}
	a.drawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(tasks), pal, pal.Bg)
}

var _ = strings.TrimSpace
