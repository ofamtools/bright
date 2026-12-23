package app

import (
	"fmt"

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
		focused := !a.tasksModalOpen() && !a.ui.agentContextFocus && t.paneIdx == activeIdx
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
			if off := a.ui.paneScrolls[p.ID]; off > 0 && hx < maxX-6 {
				total := max(off, a.ui.paneScrollMax[p.ID])
				hx = a.screen.DrawBadge(hx, t.rect.Y+1, maxX, fmt.Sprintf("SCROLL -%d/%d", off, total), pal.Bg, pal.Amber, true) + 1
			}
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
			effFocused := focused && a.ui.overlay == overlayNone
			live := effFocused && a.ui.majorMode == "terminal" && (a.ui.activeTermPaneID == "" || a.ui.activeTermPaneID == p.ID)
			a.registerTermViewport(termViewport{
				paneID:    p.ID,
				rect:      inner,
				bg:        pal.Bg,
				inOverlay: false,
				focused:   effFocused,
				live:      live,
				label:     "pane",
			})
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

	// 1. Associated Task + Subtask count (full wrapped body + star gutter!)
	a.screen.DrawText(x, y, w, "ASSOCIATED TASK", pal.Amber, pal.Surface, vt.AttrBold)
	y++
	if pane.TaskID != "" {
		taskStarred := a.isTaskStarred(pane.TaskID)
		taskText := a.taskBodyByID(pane.TaskID)
		taskW := max(6, w-starGutterWidth-2)
		taskLines, _, _ := wrapEditableText(taskText, 0, taskW)
		maxLines := max(2, (r.H-10)/2)
		truncated := len(taskLines) > maxLines
		if truncated {
			taskLines = taskLines[:maxLines]
		}
		taskFG, taskAttr := starredTextStyle(taskStarred, pal.Text, vt.AttrBold, pal)
		taskBG := pal.Surface
		if taskStarred {
			taskBG = pal.SurfaceHi
		}
		for i, ln := range taskLines {
			if y >= r.Y+r.H-5 {
				break
			}
			if taskStarred {
				a.screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1}, ' ', taskFG, taskBG, 0)
			}
			gx := a.drawStarGutter(x, y, taskStarred && i == 0, taskBG, pal)
			if i == 0 {
				a.screen.DrawText(gx, y, 2, "◆ ", pal.Amber, taskBG, vt.AttrBold)
			}
			if truncated && i == len(taskLines)-1 {
				a.screen.DrawTruncated(gx+2, y, taskW, ln+"…", taskFG, taskBG, taskAttr)
			} else {
				a.screen.DrawText(gx+2, y, taskW, ln, taskFG, taskBG, taskAttr)
			}
			y++
		}
		subCnt := 0
		for _, t := range a.ui.cache.tasks {
			if t.StringProp("parentId") == pane.TaskID {
				subCnt++
			}
		}
		if y < r.Y+r.H-3 {
			a.screen.DrawTruncated(x+starGutterWidth, y, max(4, w-starGutterWidth), fmt.Sprintf("%d subtask(s) · A reassign", subCnt), pal.Muted, pal.Surface, 0)
		}
	} else {
		a.screen.DrawTruncated(x+starGutterWidth, y, max(4, w-starGutterWidth), "No task linked (press A)", pal.Muted, pal.Surface, vt.AttrItalic)
	}
	y += 2

	// 2. Interactive Captured Artifacts (Questions, PRs, Docs, Links, Snippets)
	artHeaderY := y
	arts := a.artifactsForPaneOrTask(pane.ID, pane.TaskID)
	if y < r.Y+r.H-1 {
		a.screen.DrawTruncated(x, y, w, fmt.Sprintf("CAPTURED ARTIFACTS (%d)", len(arts)), pal.Emerald, pal.Surface, vt.AttrBold)
		y++
	}
	if y < r.Y+r.H-1 {
		a.screen.DrawTruncated(x, y, w, "a answer · o open · D diff · c copy · * star", pal.Muted, pal.Surface, 0)
		y += 2
	}

	if len(arts) == 0 {
		if y < r.Y+r.H-1 {
			a.screen.DrawTruncated(x, y, w, "PRs, links, docs, snippets & questions emitted by this pane appear here.", pal.Muted, pal.Surface, vt.AttrItalic)
		}
		return
	}

	cur := clampIdx(a.ui.agentContextIdx, len(arts))
	avail := max(0, (r.Y+r.H-1)-y)
	start := a.computeScrollWindow("agent_context", cur, len(arts), avail)
	rendered := 0
	for i := start; i < len(arts); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := arts[i]
		selected := a.ui.agentContextFocus && i == cur
		starred := a.isRecordStarred(rec)
		bg := pal.Surface
		if starred && !selected {
			bg = pal.SurfaceHi
			a.screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1}, ' ', pal.Text, bg, 0)
		}
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 1, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(r.X+1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		gx := a.drawStarGutter(x, y, starred, bg, pal)
		glyph, col, _ := a.nounStyle(rec.Kind, pal)
		a.screen.DrawText(gx, y, 2, glyph, col, bg, vt.AttrBold)
		titleFG, titleAttr := starredTextStyle(starred, pal.Text, 0, pal)
		a.screen.DrawTruncated(gx+2, y, max(4, w-starGutterWidth-2), rec.Title(), titleFG, bg, titleAttr)
		y++
		rendered++
	}
	a.drawScrollBadge(r.X+r.W-1, artHeaderY, start, rendered, len(arts), pal, pal.Surface)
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
