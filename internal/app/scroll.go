package app

import (
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"
)

// scrolloff returns the configured Vim-style vertical scrolloff margin from setting
// "ui.scrolloff" (default 3; 0 opts out; negative values clamp to 0).
func (a *App) scrolloff() int {
	return max(0, a.settingInt("ui.scrolloff", list.DefaultScrolloff))
}

// scrollOffset returns a pointer to the named viewport's scroll offset inside uiState.
func (a *App) scrollOffset(key string) *int {
	if a.ui.scrolls == nil {
		a.ui.scrolls = map[string]int{}
	}
	v := a.ui.scrolls[key]
	return &v
}

// computeScrollWindow updates and persists the top visible item index for a fixed-row
// list/table so `cursor` stays inside the visible viewport [start, start+availRows)
// with Vim-style `ui.scrolloff` margin around the cursor.
func (a *App) computeScrollWindow(key string, cursor, total, availRows int) int {
	if a.ui.scrolls == nil {
		a.ui.scrolls = map[string]int{}
	}
	if total <= 0 || availRows <= 0 {
		a.ui.scrolls[key] = 0
		return 0
	}
	cursor = clampIdx(cursor, total)
	start := list.ClampTop(a.ui.scrolls[key], cursor, total, availRows, a.scrolloff())
	a.saveScroll(key, start)
	return start
}

// saveScroll keeps a list's scroll position. The reply box needs its own while it is open,
// and the list goes back to the old one after that.
func (a *App) saveScroll(key string, start int) {
	if _, replying := a.reply.Target(); !replying {
		a.ui.scrolls[key] = start
	}
}

// computeVariableScrollWindow updates and persists the top visible index for variable-height
// lists (e.g. Tasks tree with blank spacer lines before top-level items, or Focus sections
// with section headers) so `cursor` renders inside `availRows` with Vim-style `ui.scrolloff`.
func (a *App) computeVariableScrollWindow(key string, cursor, total, availRows int, rowHeight func(idx, start int) int) int {
	if a.ui.scrolls == nil {
		a.ui.scrolls = map[string]int{}
	}
	if total <= 0 || availRows <= 0 {
		a.ui.scrolls[key] = 0
		return 0
	}
	cursor = clampIdx(cursor, total)
	start := list.ClampVariableTop(a.ui.scrolls[key], cursor, total, availRows, a.scrolloff(), func(row int, first bool) int {
		if first {
			return rowHeight(row, row)
		}
		return rowHeight(row, row-1)
	})
	a.saveScroll(key, start)
	return start
}

// drawScrollBadge renders a compact scroll position indicator (e.g. "↑ 12-34/48 ↓") when
// a list has items scrolled above or below the current viewport.
func (a *App) drawScrollBadge(rightX, y, start, rendered, total int, pal render.Palette, bg vt.Color) {
	a.screen.DrawScrollBadge(rightX, y, start, rendered, total, pal, bg)
}
