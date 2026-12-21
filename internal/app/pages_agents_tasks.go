package app

import (
	"fmt"

	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/vt"
)

// drawAgentsPage renders simultaneous multi-agent live VT100 PTY terminals on ONE screen
// with tiled layouts (grid / columns / stack / focus) and zero-lag cell blitting.
func (a *App) drawAgentsPage(r render.Rect, pal render.Palette) {
	if r.W < 20 || r.H < 8 {
		return
	}
	panes := a.mux.List()
	if len(panes) == 0 {
		a.screen.DrawText(r.X+4, r.Y+3, r.W-8, "No active agent panes yet.", pal.Text, pal.Bg, vt.AttrBold)
		a.screen.DrawText(r.X+4, r.Y+5, r.W-8, "Press  n  to spawn a live PTY for claude, codex, antigravity, omp, or zsh.", pal.Muted, pal.Bg, 0)
		return
	}

	activeIdx := clampIdx(a.ui.agentIdx, len(panes))
	tiles := computePaneTiles(r, len(panes), activeIdx, a.ui.muxLayout)

	for _, t := range tiles {
		p := panes[t.paneIdx]
		focused := t.paneIdx == activeIdx
		borderCol := pal.Border
		headerBG := pal.Surface
		if focused {
			borderCol = pal.Focus
			if a.ui.majorMode == "terminal" {
				borderCol = pal.Amber
			}
			headerBG = pal.SurfaceHi
		}

		a.screen.DrawBox(t.rect, borderCol, pal.Bg, true)

		// Tile Header Row inside box
		hx := t.rect.X + 2
		maxX := t.rect.X + t.rect.W - 2
		if maxX > hx {
			a.screen.FillRect(render.Rect{X: t.rect.X + 1, Y: t.rect.Y + 1, W: t.rect.W - 2, H: 1}, ' ', pal.Text, headerBG, 0)
			hx = a.screen.DrawText(hx, t.rect.Y+1, 2, "▸", pal.SemanticColor(p.Status), headerBG, vt.AttrBold)
			hx = a.screen.DrawTruncated(hx, t.rect.Y+1, 24, p.Title, pal.Text, headerBG, vt.AttrBold) + 1
			hx = a.screen.DrawBadge(hx, t.rect.Y+1, maxX, p.Status, pal.Bg, pal.SemanticColor(p.Status), true) + 1
			if p.TaskID != "" && hx < maxX-8 {
				a.screen.DrawTruncated(hx, t.rect.Y+1, maxX-hx, "◆ "+p.TaskID, pal.Muted, headerBG, 0)
			}
		}

		// Inner VT100 Viewport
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

	default: // grid (2xN balanced matrix — view 2, 4, or 6 agents simultaneously!)
		cols := 2
		if count > 4 {
			cols = 3
		}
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

// drawTasksPage renders the hierarchical tree of tasks wired to agents & pipelines.
func (a *App) drawTasksPage(r render.Rect, pal render.Palette) {
	if r.W < 24 || r.H < 8 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	a.screen.DrawText(padX, y, contentW, fmt.Sprintf("Tasks Outliner (%d)   i/enter edit · o below · O above · a dispatch · p pipeline · s status · d del", len(a.ui.cache.tasks)), pal.Text, pal.Bg, vt.AttrBold)
	y += 2

	panes := a.mux.List()
	panesByTask := map[string]int{}
	for _, p := range panes {
		if p.TaskID != "" {
			panesByTask[p.TaskID]++
		}
	}

	curIdx := clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))
	for i, tk := range a.ui.cache.tasks {
		level := tk.IntProp("level")
		if level < 1 {
			level = 1
		}
		// Blank line before top-level tree roots for rich, scannable hierarchy!
		if level == 1 && i > 0 {
			y++
		}
		if y >= r.Y+r.H-1 {
			break
		}

		selected := !a.ui.tasksDrawerFocus && i == curIdx
		bg := pal.Bg
		if selected {
			bg = pal.SurfaceHi
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▎', FG: pal.Focus, BG: bg, Width: 1})
		}

		indent := (level - 1) * 3
		levelCol := pal.Amber
		switch level {
		case 2:
			levelCol = pal.Blue
		case 3:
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
		}

		glyph := "◆"
		if status == "done" {
			glyph = "✓"
		} else if status == "in_progress" {
			glyph = "●"
		}

		x := padX + indent
		x = a.screen.DrawText(x, y, 2, glyph, levelCol, bg, vt.AttrBold)
		x = a.screen.DrawText(x+1, y, 8, tk.ID, pal.Muted, bg, 0)
		titleX := x + 1
		titleW := contentW - indent - 42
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

		// Right-aligned semantic pills: priority, harness, live pane count, status
		rx := padX + contentW - 32
		a.screen.DrawText(rx, y, 5, tk.StringProp("priority"), pal.SemanticColor(tk.StringProp("priority")), bg, vt.AttrBold)
		a.screen.DrawText(rx+5, y, 12, tk.StringProp("harness"), pal.Accent, bg, 0)
		if cnt := panesByTask[tk.ID]; cnt > 0 {
			a.screen.DrawBadge(rx+17, y, rx+25, fmt.Sprintf("%dpty", cnt), pal.Bg, pal.Cyan, true)
		}
		a.screen.DrawText(padX+contentW-12, y, 12, status, pal.SemanticColor(status), bg, vt.AttrBold)
		y++
	}
}

// Keep unused import check satisfied cleanly.
var _ = mux.PaneInfo{}
