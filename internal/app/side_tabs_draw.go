package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/sidetabs"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const sideZone = "side" // the kind of the click zones of the list

// winPrefixKey begins the steps between the parts of the window. No binding holds it: sideTabsKey
// and the window prefix take it themselves.
const winPrefixKey = "ctrl+w"

// sideWaysOut names the keys that lead from the list into the page, and back to where it was.
func sideWaysOut() string {
	return page.FormatKeyHint(nil, "  ", page.KeyHint{Key: winPrefixKey + " l", Label: "stage"}, page.KeyHint{Key: "esc", Label: "back"})
}

// drawSideTabs draws the list over the left edge of the window, w columns wide.
func (a *App) drawSideTabs(w, sh int, pal render.Palette) {
	h, folded, keys := sh-1, w <= foldedTabs, a.sideTabsFocused()
	_, blocked := a.releaseBlocker()
	brandFocused := keys && a.sideTabs.Row() == brandTarget
	foldFocused := keys && a.sideTabs.Row() == foldTarget
	a.screen.FillRect(render.Rect{W: w, H: h}, ' ', pal.Text, pal.Surface, 0)
	a.chrome.sideHit(render.Rect{W: w, H: h}, "")
	edge, edgeFG := '│', pal.Border
	if blocked {
		edgeFG = pal.Crimson
	}
	if keys {
		edge, edgeFG = '┃', pal.Focus
	}
	a.screen.FillRect(render.Rect{X: w - 1, W: 1, H: h}, edge, edgeFG, pal.Surface, 0)
	if folded {
		brandBG, brandFG := pal.Surface, pal.Accent
		if blocked {
			brandFG = pal.Crimson
		}
		if brandFocused {
			brandBG, brandFG = pal.FocusBg, pal.Focus
			a.screen.FillRect(render.Rect{X: 0, Y: 0, W: max(1, w-3), H: 1}, ' ', pal.Text, brandBG, vt.AttrBold)
			a.screen.DrawText(0, 0, 1, "▌", pal.Focus, brandBG, 0)
		}
		a.brandIcon.Mark(1, 0)
		a.screen.DrawText(1, 0, 2, a.brandIcon.Label("🏮"), brandFG, brandBG, vt.AttrBold)
		if !brandFocused {
			a.dressBrand(render.Rect{X: 1, W: 2, H: 1}, pal, time.Now())
		}
		a.screen.AddHit(render.HitZone{Rect: render.Rect{X: 0, Y: 0, W: max(1, w-3), H: 1}, Scope: "shell", Kind: "badge", ID: "about"})
		if foldFocused {
			a.screen.FillRect(render.Rect{X: max(0, w-3), Y: 0, W: 2, H: 1}, ' ', pal.Bg, pal.Focus, vt.AttrBold)
			a.screen.DrawText(w-3, 0, 1, "»", pal.Bg, pal.Focus, vt.AttrBold)
		} else {
			a.screen.DrawText(w-3, 0, 1, "»", pal.TextDim, pal.Surface, 0)
		}
	} else {
		a.chrome.sideHit(render.Rect{X: w - 1, W: 1, H: h}, "edge")
		a.drawBrandBar(render.Rect{X: 0, Y: 0, W: w - 1, H: 1}, "«", 3, brandFocused, foldFocused, pal)
	}
	a.chrome.sideHit(render.Rect{X: w - 4, W: 3, H: 1}, "fold")
	actions := a.sideActions()
	plan := a.plannedSideTabs(w, sh, actions)
	bottom, layout := h, plan.layout
	topY := 2 // Y=0 is the brand bar; Y=1 is always a blank line below it.
	if len(actions) > 0 {
		topY += len(actions) + 1 // action buttons + 1 blank line below them
	}
	if a.unifiedSideNavActive() && !folded && !plan.activeFirst {
		topY++ // PAGES accordion header
	}
	if keys && !folded {
		hints := []string{"j/k preview  l/enter open", "p pin  x close  esc back"}
		if a.sideTabs.Row() == brandTarget {
			hints = []string{"enter/space about & what's new", "j/k move  esc back"}
		} else if a.sideTabs.Row() == foldTarget {
			hints = []string{"enter/space compact nav", "j/k move  esc back"}
		} else if strings.HasPrefix(a.sideTabs.Row(), sideActionTargetPrefix) {
			hints = []string{"enter/space run", "j/k move  esc back"}
		} else if a.unifiedSideNavActive() && a.sideTabs.Row() == pagesAccordionTarget {
			hints = []string{"enter/space toggle pages", sideWaysOut()}
		} else if a.unifiedSideNavActive() && strings.HasPrefix(a.sideTabs.Row(), sideNavItemPrefix) {
			hints = []string{"j/k preview  l/enter open", sideWaysOut()}
		} else if a.ui.ownPageOrder() {
			hints = append([]string{"J K move   N group", "- hide     + hidden"}, hints...)
			// The first new page stays in sight: below the header and the main pages it needs
			// a gap, the head of its group, its own row and the row that counts the rest.
			room := h - mainRowCount(layout) - topY - 4
			hints = hints[:max(0, min(room, len(hints)))]
		}
		bottom -= len(hints)
		for i, text := range hints {
			a.screen.DrawTruncated(1, bottom+i, w-2, text, pal.TextDim, pal.Surface, 0)
		}
	}
	y := 2
	if len(actions) > 0 {
		for _, act := range actions {
			if y >= bottom {
				break
			}
			a.drawSideAction(render.Rect{X: 0, Y: y, W: w - 1, H: 1}, act, folded, keys && a.sideTabs.Row() == sideActionTarget(act.id), pal)
			y++
		}
		y++ // 1 blank line below the action buttons
	}
	if a.unifiedSideNavActive() && !folded && !plan.activeFirst && y < bottom {
		a.drawPagesAccordionHeader(render.Rect{Y: y, W: w - 1, H: 1}, layout, keys, pal)
		y++
	}
	if bottom > y {
		a.drawSideRows(render.Rect{Y: y, W: w - 1, H: bottom - y}, plan, folded, pal)
	}
}

// mainRowCount is how many rows the main pages take in the list.
func mainRowCount(l domain.PageLayout) (n int) {
	for _, row := range l.Rows() {
		if row.Group == domain.PagesMain {
			n++
		}
	}
	return n
}

func (c *chrome) sideHit(r render.Rect, id string) {
	c.screen.AddHit(render.HitZone{Rect: r, Scope: "shell", Kind: sideZone, ID: id, Index: -1})
}

// sideItemHasSubagentLine tells whether the item is a pane with the line of subagents.
func (a *App) sideItemHasSubagentLine(it page.SideNavItem) bool {
	kind := it.Record.Kind
	return (kind == "pane" || kind == "turn") && dotstrip.SubagentRows(it.Record, newPageSnapshot(a)) > 0
}

func sideLines(rows []sideRow, layout domain.PageLayout, nav page.SideNav, open, folded, unified, activeFirst, tasks bool, lined func(page.SideNavItem) bool) ([]sideRow, int) {
	lines := make([]sideRow, 0, len(rows)+8)
	fixed := 0
	appendPages := func() {
		for _, row := range rows {
			if row.head {
				if len(lines) > 0 && !row.line {
					lines = append(lines, sideRow{}) // a gap
				}
			} else if row.page.Group == domain.PagesMain {
				fixed++
			}
			lines = append(lines, row)
		}
		if row, ok := hiddenRow(layout); ok {
			lines = append(lines, sideRow{}, row)
		}
	}
	appendNav := func() bool {
		hasSideNav := false
		for si := range nav.Sections {
			sec := nav.Sections[si]
			if len(sec.Items) == 0 {
				continue
			}
			if !hasSideNav && len(lines) > 0 {
				lines = append(lines, sideRow{navDivider: true})
			} else if hasSideNav {
				lines = append(lines, sideRow{})
			}
			hasSideNav = true
			secCopy := sec
			lines = append(lines, sideRow{head: true, target: sideNavHeadPrefix + sec.ID, navSection: &secCopy})
			for ii := range sec.Items {
				it := sec.Items[ii]
				lines = append(lines, sideRow{target: sideNavTarget(it.ID), navItem: &it})
				if lined != nil && lined(it) {
					lines = append(lines, sideRow{subagents: &it})
				}
			}
		}
		return hasSideNav
	}

	if activeFirst && unified && !folded {
		appendNav()
		lines = append(lines, sideRow{navDivider: true})
		lines = append(lines, sideRow{target: pagesAccordionTarget, head: true, pagesAccordion: true})
		if open {
			appendPages()
		}
		return lines, 0
	}

	if open || folded {
		appendPages()
	}
	hasSideNav := false
	if unified && !folded {
		hasSideNav = appendNav()
		if !hasSideNav && !open {
			lines = append(lines, sideRow{navHint: "enter/space expand"})
		}
	}

	if hasSideNav || !open || tasks {
		fixed = 0
	}
	return lines, fixed
}

// drawSideRows draws the lines that fit. The main pages stay while the rest scrolls, unless
// they leave too little room. The last line then counts what is not in sight.
func (a *App) drawSideRows(r render.Rect, plan sideFrame, folded bool, pal render.Palette) {
	lines, fixed, on := plan.lines, plan.fixed, -1
	if a.sideTabsFocused() && len(plan.targets) != 0 {
		on = a.sideTabs.Place(plan.targets)
	}
	cursor := -1
	if a.sideTabs.Dragging() && a.moves.moving() != "" {
		cursor = slices.IndexFunc(lines, func(row sideRow) bool { return row.target != "" && orderedName(row) == a.moves.moving() })
	} else if on >= 0 && a.sideTabs.Row() != brandTarget && a.sideTabs.Row() != foldTarget && (plan.activeFirst || a.sideTabs.Row() != pagesAccordionTarget) && !strings.HasPrefix(a.sideTabs.Row(), sideActionTargetPrefix) {
		cursor = slices.IndexFunc(lines, func(row sideRow) bool { return row.target != "" && row.target == a.sideTabs.Row() })
	}
	if r.H < fixed+sideTabsFixed {
		fixed = 0
	}
	room, top := r.H-fixed, 0
	if len(lines) > r.H {
		room--
		at := cursor - fixed
		if at < 0 {
			at = -1
		}
		if at >= 0 && cursor+1 < len(lines) && lines[cursor+1].subagents != nil {
			a.sideTabs.SettleScroll(at+1, len(lines)-fixed, room) // its line stays in sight
		}
		top = a.sideTabs.SettleScroll(at, len(lines)-fixed, room)
	}
	current, taken := a.currentSideRow(plan.layout.Rows()), a.takenNumbers()
	y := r.Y
	inSight := func(i int) bool { return i < fixed || i >= fixed+top && i < fixed+top+room }
	for i, row := range lines {
		if !inSight(i) {
			continue
		}
		// A pane and its line are drawn both or neither.
		if row.subagents != nil && !inSight(i-1) || row.navItem != nil && i+1 < len(lines) && lines[i+1].subagents != nil && !inSight(i+1) {
			y++
			continue
		}
		if taken[row.page.Key] && a.ui.ownPageOrder() {
			row.page.Key = "" // this number opens something else
		}
		rowRect := render.Rect{X: r.X, Y: y, W: r.W, H: 1}
		switch {
		case row.navDivider:
			a.screen.DrawTruncated(r.X+1, y, max(1, r.W-2), strings.Repeat("─", max(1, r.W-2)), pal.Border, pal.Surface, 0)
		case row.pagesAccordion:
			a.drawPagesAccordionHeader(rowRect, plan.layout, a.sideTabsFocused(), pal)
		case row.navHint != "":
			a.screen.DrawTruncated(r.X+2, y, max(1, r.W-3), row.navHint, pal.Muted, pal.Surface, vt.AttrItalic)
		case row.navSection != nil:
			a.drawSideNavHead(rowRect, *row.navSection, pal)
		case row.navItem != nil:
			a.drawSideNavItem(rowRect, *row.navItem, i == cursor, pal)
		case row.subagents != nil:
			a.drawSideSubagents(rowRect, *row.subagents, i == cursor+1, pal)
		case row.target == hiddenTarget:
			a.chrome.drawHiddenRow(rowRect, row, folded, pal)
		case row.target != "":
			a.drawSideRow(rowRect, row, folded, row.target == current || a.showsTask(row), i == cursor, pal)
		}
		y++
	}
	if len(lines) > r.H {
		a.chrome.drawSideMore(render.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, lines[fixed:fixed+top], lines[fixed+top+room:], folded, pal)
	}
}

// drawSideMore says how many rows are above and below, in gold when one of them is new.
func (c *chrome) drawSideMore(r render.Rect, above, below []sideRow, folded bool, pal render.Palette) {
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
	c.screen.DrawTruncated(x, r.Y, r.X+r.W-x, text, fg, pal.Surface, 0)
	c.sideHit(r, "more")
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
	if !a.ui.settingBool("ui.side_tabs_badges", true) {
		count = ""
	}
	icon := cmp.Or(p.Icon, "·")
	switch {
	case p.Key != "" && p.Sign != "":
		icon, mark, name, attr = p.Key, pal.Gold, pal.Gold, vt.AttrBold
		count, countFG = strings.TrimSpace(count+" "+strings.TrimSpace(pageTabIcon(p.Sign, false))), pal.Gold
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
	releaseAlert := false
	if !on && !open && p.Kind == "builtin" {
		switch pageID(p.ID) {
		case pageQueues, pageReleases, pagePipelines, pageCoordination:
			if _, blocked := a.releaseBlocker(); blocked {
				mark, name, attr = pal.Crimson, pal.Rose, vt.AttrBold
				count, countFG = "!", pal.Crimson
				releaseAlert = true
			}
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
	if p.Pinned && (!folded || count == "") {
		count = strings.TrimSpace(count + " " + pageTabIcon("", true))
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
		a.chrome.sideHit(r, row.target)
	}
	if p.Kind == "builtin" && pageID(p.ID) == pageQuestions && !row.head {
		defer a.runDecisionRow(r, on, pal) // over the finished row
	}
	end := r.X + r.W - 1
	if row.head {
		a.chrome.drawSideHead(r, row, folded, open || on, bg, name, pal)
		return
	}
	active := max(p.Status.Active, p.Working)
	waiting := max(p.Status.Waiting, p.Waiting)
	done := p.Status.Done
	animOn := active > 0 && !releaseAlert && a.ui.settingBool(domain.NavActivityAnimationSetting, true)
	gutterOn := a.ui.settingBool(domain.NavStatusGutterSetting, true)
	gutterGlyph, gutterFG := navStatusGutter(active, waiting, done, open, pal)
	now := a.frameTime()
	if now.IsZero() {
		now = time.Now()
	}
	phaseOff := float64(r.Y%7) * 0.14

	x := r.X + 1
	if folded {
		if !on && gutterOn && gutterGlyph != "" {
			a.screen.DrawText(r.X, r.Y, 1, gutterGlyph, gutterFG, bg, vt.AttrBold)
		}
		nextX := a.screen.DrawText(x, r.Y, 1, icon, mark, bg, attr)
		animW := max(1, nextX-x)
		if p.Group == domain.PagesMain {
			a.screen.DrawTruncated(nextX+1, r.Y, 2, count, countFG, bg, vt.AttrBold)
		} else {
			a.screen.DrawText(nextX, r.Y, 3, runewidth.Truncate(p.Title, 2, ""), name, bg, attr)
			animW = min(3, max(1, r.X+r.W-x))
		}
		if animOn {
			a.dressNavActivity(render.Rect{X: x, Y: r.Y, W: animW, H: 1}, bg, name, attr, open, phaseOff, pal, now)
		}
		return
	}
	if gutterOn && r.W >= 8 {
		gutterX := end - 1
		if gutterGlyph != "" {
			a.screen.DrawText(gutterX, r.Y, 1, gutterGlyph, gutterFG, bg, vt.AttrBold)
		}
		end -= 2
	}
	if p.Kind == "task" {
		x += 2
	}
	a.screen.DrawText(x, r.Y, 1, icon, mark, bg, attr)
	if count != "" {
		end -= runewidth.StringWidth(count) + 1
		a.screen.DrawText(end+1, r.Y, r.W, count, countFG, bg, vt.AttrBold)
	}
	titleStart := x + 2
	titleW := max(0, end-titleStart)
	a.screen.DrawTruncated(titleStart, r.Y, titleW, p.Title, name, bg, attr)
	if animOn && titleW > 0 {
		animStart := x
		if on {
			// Keep focus icon in pal.Focus; animate the nav link label cleanly.
			animStart = titleStart
		}
		renderedTitleW := min(titleW, runewidth.StringWidth(p.Title))
		animEnd := min(end, titleStart+renderedTitleW)
		if animEnd > animStart {
			a.dressNavActivity(render.Rect{X: animStart, Y: r.Y, W: animEnd - animStart, H: 1}, bg, name, attr, open, phaseOff, pal, now)
		}
	}
}

func (c *chrome) drawSideHead(r render.Rect, row sideRow, folded, lit bool, bg, litFG vt.Color, pal render.Palette) {
	if folded {
		c.screen.DrawText(r.X+1, r.Y, 3, "───", pal.Border, bg, 0)
		return
	}
	text, fg := strings.ToUpper(row.page.Title), pal.Muted
	if row.line {
		if fg = pal.Border; lit {
			fg = litFG
		}
		c.screen.DrawTruncated(r.X+1, r.Y, r.W-2, strings.Repeat("─", r.W-2), fg, bg, 0)
		return
	}
	if row.closed {
		text = "▸ " + text
		if row.page.Sign != "" {
			fg = pal.Gold
		}
	}
	if lit {
		fg = litFG
	}
	n, asks := strconv.Itoa(row.rows), ""
	if row.page.Waiting > 0 {
		asks = "?" + strconv.Itoa(row.page.Waiting)
	}
	c.screen.DrawTruncated(r.X+1, r.Y, r.W-len(n)-len(asks)-4, text, fg, bg, vt.AttrBold)
	c.screen.DrawText(r.X+r.W-2-len(n)-len(asks), r.Y, len(asks), asks, pal.Amber, bg, vt.AttrBold)
	c.screen.DrawText(r.X+r.W-1-len(n), r.Y, len(n), n, fg, bg, 0)
}

// drawHiddenRow counts what is hidden, in amber when something waits there.
func (c *chrome) drawHiddenRow(r render.Rect, row sideRow, folded bool, pal render.Palette) {
	text, fg := strconv.Itoa(row.rows)+" hidden", pal.TextDim
	if folded {
		text = "+" + strconv.Itoa(row.rows)
	}
	if row.page.Sign != "" {
		fg = pal.Gold
	}
	if row.page.Waiting > 0 {
		fg = pal.Amber
		if !folded {
			text += "  ?" + strconv.Itoa(row.page.Waiting)
		}
	}
	c.screen.DrawTruncated(r.X+1, r.Y, r.W-1, text, fg, pal.Surface, 0)
	c.sideHit(r, hiddenTarget)
}

// drawQuietBar is the top bar while the tabs are at the side: the name of the page and the
// badges. While the list is hidden it also says how many pages are new.
func (a *App) drawQuietBar(x, sw int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: x, W: sw - x, H: 1}, ' ', pal.Text, pal.Surface, 0)
	_, ends := a.pagesForTabs()
	waiting, hidden, used := 0, x == 0, x
	if hidden {
		used += 2 // the sign that shows the list
		for _, p := range a.pageRows() {
			if p.Sign != "" {
				waiting++
			}
		}
	}
	a.pageTabs.place(nil, waiting, ends)
	name := a.openPageBadge(pal)
	name.fg, name.bg = pal.Text, pal.Surface
	showBrand := hidden && a.ui.settingBool("ui.nested_nav_brand", true)
	if showBrand {
		used += 1 + badgesWidth(topBadge{label: brandLabel})
	}
	bar := squeeze(topBar{badges: a.topBadges(pal, facts), loose: name, noBrand: !showBrand}, used+textWidth(a.pageTabs.more()), sw)
	end := sw - badgesWidth(bar.badges...)
	if !bar.noBrand {
		x = a.drawBrand(1, 0, end, pal) + 1
	}
	if hidden {
		a.screen.DrawText(x+1, 0, 1, "»", pal.TextDim, pal.Surface, 0)
		a.chrome.sideHit(render.Rect{X: x, W: 3, H: 1}, "show")
		x += 2
	}
	x = a.screen.DrawBadge(x, 0, end, bar.loose.label, bar.loose.fg, bar.loose.bg, true) + 1
	x = a.chrome.drawBarSign(x, end, a.pageTabs.more(), "pages", pal.Gold, vt.AttrBold, pal)
	a.chrome.drawBarEnd(bar.badges, x, sw, pal, facts)
}

// openPageBadge is the name of the open page, also of a main one.
func (a *App) openPageBadge(pal render.Palette) topBadge {
	name := a.untabbedPage(pal)
	for _, p := range a.ui.standardMainPages() {
		if a.ui.onPage(p.id) {
			name.label = a.ui.mainLabel(p.id, p.label)
		}
	}
	return name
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
			a.sideTabs.Drag(true)
		}
		return
	case "more":
		a.sideTabs.Scroll(3)
		return
	}
	a.mouse.ResetClickTracking()
	a.ui.setOmniReturn(false)
	a.over.dismissOverlayOnMouse()
	a.ui.exitTransientModes()
	a.resetPrefixes()
	switch {
	case strings.HasPrefix(z.ID, sideActionTargetPrefix):
		if act, ok := a.sideActionByTarget(z.ID); ok {
			a.runSideAction(act)
		}
	case z.ID == pagesAccordionTarget:
		a.togglePagesAccordion()
	case strings.HasPrefix(z.ID, sideNavItemPrefix):
		a.openSideTab(z.ID)
	case z.ID == hiddenTarget:
		a.openHiddenPages("")
	case z.ID == "show":
		a.focusSideTabs()
	case z.ID == "fold" && over:
		a.sideTabs.Leave()
	case z.ID == "fold":
		a.foldSideTabs("")
	default:
		a.openSideTab(z.ID)
	}
}

// dropSideEdge ends a drag of the edge: only now does the list change its width, so that the
// panes get one new size.
func (a *App) dropSideEdge(x int) {
	if a.sideTabs.Drag(false) {
		if width := max(16, min(x+1, 40)); width != a.sideTabs.Width() {
			a.keepSideTabs(sidetabs.Width, strconv.Itoa(width))
		}
	}
}

// isSideZone is true for the parts of the list that are not the tab of a page.
func isSideZone(z render.HitZone) bool { return z.Scope == "shell" && z.Kind == sideZone }
