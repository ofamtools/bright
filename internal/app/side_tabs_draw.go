package app

import (
	"fmt"
	"slices"
	"strconv"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const sideZone = "side" // the kind of the click zones of the list

// drawSideTabs draws the list over the left edge of the window, w columns wide.
func (a *App) drawSideTabs(w, sh int, pal render.Palette) {
	h, folded, keys := sh-1, w <= foldedTabs, a.sideTabsFocused()
	a.screen.FillRect(render.Rect{W: w, H: h}, ' ', pal.Text, pal.Surface, 0)
	a.sideHit(render.Rect{W: w, H: h}, "")
	edge, edgeFG := '│', pal.Border
	if keys {
		edge, edgeFG = '┃', pal.Focus
	}
	a.screen.FillRect(render.Rect{X: w - 1, W: 1, H: h}, edge, edgeFG, pal.Surface, 0)
	if folded {
		a.screen.DrawText(1, 0, 2, "br", pal.Accent, pal.Surface, vt.AttrBold)
		a.screen.DrawText(w-3, 0, 1, "»", pal.TextDim, pal.Surface, 0)
	} else {
		a.sideHit(render.Rect{X: w - 1, W: 1, H: h}, "edge")
		a.screen.DrawBadge(1, 0, w-3, brandLabel, pal.Bg, pal.Accent, true)
		a.screen.DrawText(w-3, 0, 1, "«", pal.TextDim, pal.Surface, 0)
	}
	a.sideHit(render.Rect{X: w - 4, W: 3, H: 1}, "fold")
	bottom := h
	if keys && !folded {
		bottom -= 2
		a.screen.DrawTruncated(1, h-2, w-2, "enter open   p pin", pal.TextDim, pal.Surface, 0)
		a.screen.DrawTruncated(1, h-1, w-2, "x close    esc back", pal.TextDim, pal.Surface, 0)
	}
	a.drawSideRows(render.Rect{Y: 2, W: w - 1, H: bottom - 2}, folded, pal)
}

func (a *App) sideHit(r render.Rect, id string) {
	a.screen.AddHit(render.HitZone{Rect: r, Scope: "shell", Kind: sideZone, ID: id, Index: -1})
}

// drawSideRows draws the lines that fit. The main pages stay while the rest scrolls, unless
// they leave too little room. The last line then counts what is not in sight.
func (a *App) drawSideRows(r render.Rect, folded bool, pal render.Palette) {
	pages := a.pageRows()
	rows := a.sideRowsOf(pages)
	lines := make([]sideRow, 0, len(rows)+2)
	fixed, on := 0, -1
	if a.sideTabsFocused() {
		targets := a.sideTargets(rows)
		on = a.sideTabs.place(targets)
	}
	for _, row := range rows {
		if row.head {
			lines = append(lines, sideRow{}) // a gap
		} else if row.page.Group == domain.PagesMain {
			fixed++
		}
		lines = append(lines, row)
	}
	cursor := -1
	if on >= 0 {
		cursor = slices.IndexFunc(lines, func(row sideRow) bool { return row.target != "" && row.target == a.sideTabs.row() })
	}
	if a.sideTabs.isOpen(domain.PagesTask) || r.H < fixed+sideTabsFixed {
		fixed = 0
	}
	room, top := r.H-fixed, 0
	if len(lines) > r.H {
		room--
		at := cursor - fixed
		if at < 0 {
			at = -1
		}
		top = a.sideTabs.settleScroll(at, len(lines)-fixed, room)
	}
	current := a.currentSideRow(pages)
	y := r.Y
	for i, row := range lines {
		if i >= fixed && (i < fixed+top || i >= fixed+top+room) {
			continue
		}
		if row.target != "" {
			a.drawSideRow(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, row, folded, row.target == current || a.showsTask(row), i == cursor, pal)
		}
		y++
	}
	if len(lines) > r.H {
		a.drawSideMore(render.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, lines[fixed:fixed+top], lines[fixed+top+room:], folded, pal)
	}
}

// drawSideMore says how many rows are above and below, in gold when one of them is new.
func (a *App) drawSideMore(r render.Rect, above, below []sideRow, folded bool, pal render.Palette) {
	count := func(rows []sideRow) (n, fresh int) {
		for _, row := range rows {
			if row.target != "" && !row.head {
				n++
			}
			if row.page.Sign != "" {
				fresh++
			}
		}
		return n, fresh
	}
	up, freshUp := count(above)
	down, freshDown := count(below)
	text, x := "", r.X+2
	if up > 0 {
		text = fmt.Sprintf("▴ %d  ", up)
	}
	if down > 0 {
		text += fmt.Sprintf("▾ %d more", down)
	}
	fg := pal.TextDim
	if freshUp+freshDown > 0 {
		fg = pal.Gold
	}
	if folded {
		text, x = fmt.Sprintf("▾%d", down), r.X+1
		if down == 0 {
			text = fmt.Sprintf("▴%d", up)
		}
	} else if n := freshUp + freshDown; n > 0 {
		text += fmt.Sprintf(" · %d new", n)
	}
	a.screen.DrawTruncated(x, r.Y, r.X+r.W-x, text, fg, pal.Surface, 0)
	a.sideHit(r, "more")
}

func (a *App) drawSideRow(r render.Rect, row sideRow, folded, open, on bool, pal render.Palette) {
	p, bg := row.page, pal.Surface
	name, mark := pal.TextDim, pal.Muted
	attr := vt.Attr(0)
	count, countFG := "", pal.Emerald
	if p.Working > 0 {
		count = strconv.Itoa(p.Working)
	}
	if p.Waiting > 0 {
		count, countFG = strconv.Itoa(p.Waiting), pal.Amber
	}
	if p.New > 0 {
		countFG = newDecisionColor(pal)
		count, name, attr = "◆"+strconv.Itoa(p.New), countFG, vt.AttrBold
		if folded && p.New > 9 {
			count = "◆+"
		}
	}
	icon := p.Icon
	switch {
	case p.Key != "":
		icon = p.Key
	case p.Sign != "":
		icon, mark, name, attr = pageTabIcon(p.Sign, false), pal.Gold, pal.Gold, vt.AttrBold
	case p.Kind == "task":
		icon = "○"
		if p.Waiting > 0 {
			icon, mark = "?", pal.Amber
		} else if p.Working > 0 {
			icon, mark = "●", pal.Emerald
		}
	}
	switch {
	case on:
		bg, name, mark, attr = pal.FocusBg, pal.Text, pal.Focus, vt.AttrBold
	case open && p.Kind == "task":
		name, attr = pal.Text, vt.AttrBold
	case open:
		bg, name, mark, countFG, attr = pal.Accent, pal.Bg, pal.Bg, pal.Bg, vt.AttrBold
	}
	if bg != pal.Surface {
		a.screen.FillRect(r, ' ', name, bg, 0)
	}
	if on {
		a.screen.DrawText(r.X, r.Y, 1, "▌", pal.Focus, bg, 0)
	}
	if t, ok := sideTopTab(p); ok && !row.head {
		a.screen.AddHit(render.HitZone{Rect: r, Scope: "shell", Kind: "tab", ID: tabTarget(t), Index: -1})
	} else {
		a.sideHit(r, row.target)
	}
	if p.Kind == "builtin" && pageID(p.ID) == pageQuestions && !row.head {
		defer a.runDecisionRow(r, on, pal) // over the finished row
	}
	end := r.X + r.W - 1
	if row.head {
		a.drawSideHead(r, row, folded, open || on, bg, name, pal)
		return
	}
	x := r.X + 1
	if folded {
		x = a.screen.DrawText(x, r.Y, 1, icon, mark, bg, attr)
		if p.Group == domain.PagesMain {
			a.screen.DrawTruncated(x+1, r.Y, 2, count, countFG, bg, vt.AttrBold)
		} else {
			a.screen.DrawText(x, r.Y, 3, runewidth.Truncate(p.Title, 2, ""), name, bg, attr)
		}
		return
	}
	if p.Kind == "task" {
		x += 2
	}
	a.screen.DrawText(x, r.Y, 1, icon, mark, bg, attr)
	if count != "" {
		end -= runewidth.StringWidth(count) + 1
		a.screen.DrawText(end+1, r.Y, r.W, count, countFG, bg, vt.AttrBold)
	}
	a.screen.DrawTruncated(x+2, r.Y, end-x-2, p.Title, name, bg, attr)
}

func (a *App) drawSideHead(r render.Rect, row sideRow, folded, lit bool, bg, litFG vt.Color, pal render.Palette) {
	if folded {
		a.screen.DrawText(r.X+1, r.Y, 3, "───", pal.Border, bg, 0)
		return
	}
	text, fg := map[string]string{domain.PagesNew: "NEW FROM AGENTS", domain.PagesPinned: "PINNED"}[row.page.Group], pal.Muted
	if !a.sideTabs.isOpen(row.page.Group) {
		text = "▸ " + text
		if row.page.Sign != "" {
			fg = pal.Gold
		}
	}
	if lit {
		fg = litFG
	}
	n := strconv.Itoa(row.rows)
	a.screen.DrawTruncated(r.X+1, r.Y, r.W-len(n)-3, text, fg, bg, vt.AttrBold)
	a.screen.DrawText(r.X+r.W-1-len(n), r.Y, len(n), n, fg, bg, 0)
}

// drawQuietBar is the top bar while the tabs are at the side: the name of the page and the
// badges. While the list is hidden it also says how many pages are new.
func (a *App) drawQuietBar(x, sw int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: x, W: sw - x, H: 1}, ' ', pal.Text, pal.Surface, 0)
	_, ends := a.pagesForTabs()
	waiting, hidden := 0, x == 0
	if hidden {
		for _, p := range a.pageRows() {
			if p.Sign != "" {
				waiting++
			}
		}
	}
	a.pageTabs.place(nil, waiting, ends)
	name := a.untabbedPage(pal)
	for _, p := range pageOrder {
		if a.ui.onPage(p.id) {
			name.label = a.mainLabel(p.id, p.label)
		}
	}
	name.fg, name.bg = pal.Text, pal.Surface
	used := x + textWidth(a.pageTabs.more())
	if hidden {
		used += 2
	}
	bar := squeeze(topBar{badges: a.topBadges(pal, facts), loose: name, noBrand: true}, used, sw)
	if hidden {
		a.screen.DrawText(x+1, 0, 1, "»", pal.TextDim, pal.Surface, 0)
		a.sideHit(render.Rect{X: x, W: 3, H: 1}, "show")
		x += 2
	}
	end := sw - badgesWidth(bar.badges...)
	x = a.screen.DrawBadge(x, 0, end, bar.loose.label, bar.loose.fg, bar.loose.bg, true) + 1
	x = a.drawBarSign(x, end, a.pageTabs.more(), "pages", pal.Gold, vt.AttrBold, pal)
	a.drawBarEnd(bar.badges, x, sw, pal, facts)
}

// clickSideTab handles a click on the list that is not on the tab of a page. The keys stay in the page.
func (a *App) clickSideTab(z render.HitZone) {
	sw, _ := a.screen.Size()
	over := a.sideTabsOverWidth(sw) > 0
	switch z.ID {
	case "":
		return
	case "edge":
		if !over {
			a.sideTabs.drag(true)
		}
		return
	case "more":
		a.sideTabs.scroll(3)
		return
	}
	a.mouse.resetClickTracking()
	a.dismissOverlayOnMouse()
	a.ui.exitTransientModes()
	a.resetPrefixes()
	switch {
	case z.ID == "show":
		a.focusSideTabs()
	case z.ID == "fold" && over:
		a.sideTabs.leave()
	case z.ID == "fold":
		a.foldSideTabs("")
	default:
		a.openSideTab(z.ID)
	}
}

// dropSideEdge ends a drag of the edge: only now does the list change its width, so that the
// panes get one new size.
func (a *App) dropSideEdge(x int) {
	if a.sideTabs.drag(false) {
		if width := max(16, min(x+1, 40)); width != a.sideTabs.width() {
			a.keepSideTabs(sideWidth, strconv.Itoa(width))
		}
	}
}

// isSideZone is true for the parts of the list that are not the tab of a page.
func isSideZone(z render.HitZone) bool { return z.Scope == "shell" && z.Kind == sideZone }
