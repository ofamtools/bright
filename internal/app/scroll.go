package app

import (
	"fmt"

	"bright/internal/render"
	"bright/internal/vt"
)

// scrollOffset returns a pointer to the named viewport's scroll offset inside uiState.
func (a *App) scrollOffset(key string) *int {
	if a.ui.scrolls == nil {
		a.ui.scrolls = map[string]int{}
	}
	v := a.ui.scrolls[key]
	return &v
}

// computeScrollWindow updates and persists the top visible item index for a fixed-row
// list/table so `cursor` is always strictly inside the visible viewport [start, start+availRows).
func (a *App) computeScrollWindow(key string, cursor, total, availRows int) int {
	if a.ui.scrolls == nil {
		a.ui.scrolls = map[string]int{}
	}
	if total <= 0 || availRows <= 0 {
		a.ui.scrolls[key] = 0
		return 0
	}
	cursor = clampIdx(cursor, total)
	start := a.ui.scrolls[key]
	if start < 0 {
		start = 0
	}
	if cursor < start {
		start = cursor
	}
	if cursor >= start+availRows {
		start = cursor - availRows + 1
	}
	maxStart := total - availRows
	if maxStart < 0 {
		maxStart = 0
	}
	if start > maxStart {
		start = maxStart
	}
	a.ui.scrolls[key] = start
	return start
}

// computeVariableScrollWindow updates and persists the top visible index for variable-height
// lists (e.g. Tasks tree with blank spacer lines before top-level items, or Focus sections
// with section headers) so `cursor` is guaranteed to render inside `availRows`.
func (a *App) computeVariableScrollWindow(key string, cursor, total, availRows int, rowHeight func(idx, start int) int) int {
	if a.ui.scrolls == nil {
		a.ui.scrolls = map[string]int{}
	}
	if total <= 0 || availRows <= 0 {
		a.ui.scrolls[key] = 0
		return 0
	}
	cursor = clampIdx(cursor, total)
	start := a.ui.scrolls[key]
	if start < 0 {
		start = 0
	}
	if start >= total {
		start = total - 1
	}
	if cursor < start {
		start = cursor
	}
	for start < cursor {
		used := 0
		for i := start; i <= cursor; i++ {
			used += rowHeight(i, start)
		}
		if used <= availRows {
			break
		}
		start++
	}
	a.ui.scrolls[key] = start
	return start
}

// drawScrollBadge renders a compact scroll position indicator (e.g. "↑ 12-34/48 ↓") when
// a list has items scrolled above or below the current viewport.
func (a *App) drawScrollBadge(rightX, y, start, rendered, total int, pal render.Palette, bg vt.Color) {
	if total <= 0 || rendered <= 0 || (start == 0 && start+rendered >= total) {
		return
	}
	up := " "
	if start > 0 {
		up = "↑"
	}
	dn := " "
	if start+rendered < total {
		dn = "↓"
	}
	txt := fmt.Sprintf("%s %d-%d/%d %s", up, start+1, min(start+rendered, total), total, dn)
	x := rightX - len([]rune(txt))
	if x < 0 {
		return
	}
	a.screen.DrawText(x, y, len([]rune(txt))+1, txt, pal.Cyan, bg, vt.AttrBold)
}
