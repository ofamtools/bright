package panenav

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

// RailConfig controls how DrawRail renders the nested left pane navigation rail.
type RailConfig struct {
	Title         string
	SelectedTitle string
	SelectedKey   string
	ActivePaneID  string
	StablePanes   bool
	Focused       bool
	Live          bool
	Scroll        int
	Now           time.Time
}

// RailWidth returns the responsive width of the nested left rail, or 0 for narrow screens.
func RailWidth(totalW int) int {
	switch {
	case totalW >= 150:
		return 34
	case totalW >= 110:
		return 30
	case totalW >= 80:
		return 26
	default:
		return 0
	}
}

type railLine struct {
	head    bool
	gap     bool
	sec     Section
	itemIdx int
	item    Item
}

// DrawRail draws the screenshot-style nested left navigation rail and returns the settled scroll offset.
func DrawRail(s *render.Screen, area render.Rect, list List, cfg RailConfig, pal render.Palette) int {
	if area.W < 12 || area.H < 5 {
		return 0
	}
	s.FillRect(area, ' ', pal.Text, pal.Surface, 0)

	// Right vertical divider: pal.Focus only when rail has active live focus.
	edge, edgeFG := '│', pal.Border
	if cfg.Focused && cfg.Live {
		edge, edgeFG = '┃', pal.Focus
	}
	s.FillRect(render.Rect{X: area.X + area.W - 1, Y: area.Y, W: 1, H: area.H}, edge, edgeFG, pal.Surface, 0)

	innerW := area.W - 1
	// Row 0: ‹ Pages  <Title>          <N open>
	backLabel := "‹ Pages"
	backRect := render.Rect{X: area.X + 1, Y: area.Y, W: len(backLabel), H: 1}
	s.DrawText(backRect.X, backRect.Y, backRect.W, backLabel, pal.Cyan, pal.Surface, vt.AttrBold)
	s.AddHit(render.HitZone{Rect: backRect, Scope: "page", Kind: "nav_back", ID: "pages", Index: -1})

	countBadge := fmt.Sprintf("%d", list.OpenCount)
	titleX := area.X + 1 + len(backLabel) + 2
	titleMax := innerW - (titleX - area.X) - len(countBadge) - 2
	if titleMax > 2 {
		s.DrawTruncated(titleX, area.Y, titleMax, cfg.Title, pal.Text, pal.Surface, vt.AttrBold)
	}
	s.DrawText(area.X+innerW-len(countBadge)-1, area.Y, len(countBadge), countBadge, pal.Emerald, pal.Surface, vt.AttrBold)

	// Row 1: Breadcrumb "<Title> › <Selected>"
	crumb := cfg.Title
	if cfg.SelectedTitle != "" {
		crumb += " › " + cfg.SelectedTitle
	}
	s.DrawTruncated(area.X+1, area.Y+1, innerW-2, crumb, pal.TextDim, pal.Surface, 0)

	// Row 2: Active filter badges + rule
	filterLine := strings.Join(list.Filters, " ")
	if filterLine != "" {
		s.DrawTruncated(area.X+1, area.Y+2, innerW-2, filterLine, pal.Muted, pal.Surface, 0)
	} else {
		s.DrawHLine(area.X+1, area.Y+2, innerW-2, pal.Border, pal.Surface)
	}

	// Bottom hint row
	footH := 1
	s.DrawTruncated(area.X+1, area.Y+area.H-1, innerW-2, "h ‹ pages · l focus · s new", pal.Muted, pal.Surface, 0)

	listTop := area.Y + 3
	listH := area.H - 3 - footH
	if listH <= 0 {
		return 0
	}

	// Build visual lines with section headers and spacing.
	lines := make([]railLine, 0, len(list.Items)+8)
	var lastSec Section = -1
	cursorLine := -1
	for i, it := range list.Items {
		if it.Section != lastSec {
			if len(lines) > 0 {
				lines = append(lines, railLine{gap: true})
			}
			lines = append(lines, railLine{head: true, sec: it.Section})
			lastSec = it.Section
		}
		if it.Key == cfg.SelectedKey {
			cursorLine = len(lines)
		}
		lines = append(lines, railLine{itemIdx: i, item: it})
	}

	if len(lines) == 0 {
		s.DrawTruncated(area.X+2, listTop+1, innerW-3, "No open panes · s new", pal.Muted, pal.Surface, 0)
		return 0
	}

	scroll := cfg.Scroll
	if cursorLine >= 0 {
		if cursorLine < scroll {
			scroll = cursorLine
		}
		if cursorLine >= scroll+listH {
			scroll = cursorLine - listH + 1
		}
	}
	maxScroll := max(0, len(lines)-listH)
	scroll = max(0, min(scroll, maxScroll))

	for row := 0; row < listH && scroll+row < len(lines); row++ {
		ln := lines[scroll+row]
		y := listTop + row
		r := render.Rect{X: area.X, Y: y, W: innerW, H: 1}
		if ln.gap {
			continue
		}
		if ln.head {
			drawSectionHead(s, r, ln.sec, list.SectionCounts[ln.sec], cfg.StablePanes, pal)
			continue
		}
		isSelected := ln.item.Key == cfg.SelectedKey
		isActivePane := !ln.item.IsPage() && ln.item.PaneID != "" && ln.item.PaneID == cfg.ActivePaneID
		drawRailItem(s, r, ln.item, ln.itemIdx, isSelected, isActivePane, cfg.Focused && cfg.Live, cfg.Now, pal)
	}
	return scroll
}

func drawSectionHead(s *render.Screen, r render.Rect, sec Section, count int, stablePanes bool, pal render.Palette) {
	label := fmt.Sprintf("%s (%d)", SectionName(sec, stablePanes), count)
	fg := pal.Muted
	switch sec {
	case SecNeedsYou:
		fg = pal.Orange
	case SecWorking:
		fg = pal.Emerald
	case SecPanes:
		fg = pal.Cyan
	}
	s.DrawTruncated(r.X+1, r.Y, r.W-2, label, fg, pal.Surface, vt.AttrBold)
}

func drawRailItem(s *render.Screen, r render.Rect, it Item, idx int, selected, activePane, focusedLive bool, now time.Time, pal render.Palette) {
	bg := pal.Surface
	titleFG := pal.TextDim
	attr := vt.Attr(0)

	if it.IsPage() {
		if selected && focusedLive {
			bg, titleFG, attr = pal.FocusBg, pal.Text, vt.AttrBold
		} else if selected {
			bg, titleFG, attr = pal.SurfaceHi, pal.Text, vt.AttrBold
		}
		if bg != pal.Surface {
			s.FillRect(r, ' ', titleFG, bg, 0)
		}
		if selected && focusedLive {
			s.SetCell(r.X, r.Y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		x := r.X + 2
		if it.PageKey != "" {
			s.DrawText(x, r.Y, 1, it.PageKey, pal.Muted, bg, 0)
			x += 2
		}
		s.DrawTruncated(x, r.Y, r.X+r.W-1-x, it.Title, titleFG, bg, attr)
		s.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "nav_page", ID: it.PageID, Index: idx})
		return
	}

	if it.State == StateClosed {
		titleFG = pal.Muted
	} else if it.Assigned {
		titleFG = it.Color
	} else {
		titleFG = pal.Text
	}

	switch {
	case selected && focusedLive:
		bg, titleFG, attr = pal.FocusBg, pal.Text, vt.AttrBold
	case selected || activePane:
		bg, attr = pal.SurfaceHi, vt.AttrBold
		if it.State == StateClosed {
			titleFG = pal.TextDim
		} else {
			titleFG = pal.Text
		}
	}
	if bg != pal.Surface {
		s.FillRect(r, ' ', titleFG, bg, 0)
	}
	if selected && focusedLive {
		s.SetCell(r.X, r.Y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	} else {
		s.SetCell(r.X+1, r.Y, vt.Cell{Rune: '▎', FG: it.Color, BG: bg, Width: 1})
	}

	mark, markFG := StateMark(it.State, pal)
	s.DrawText(r.X+2, r.Y, 1, mark, markFG, bg, 0)

	// Right-aligned age & optional short need badge.
	right := r.X + r.W - 1
	age := domain.AgeSince(it.At, now)
	if age != "" {
		aw := runewidth.StringWidth(age)
		right -= aw
		ageFG := pal.Muted
		if selected && focusedLive {
			ageFG = pal.TextDim
		}
		s.DrawText(right, r.Y, aw, age, ageFG, bg, 0)
		right--
	}
	if it.Need != "" && right-(r.X+4) > 12 {
		nw := runewidth.StringWidth(it.Need)
		right -= nw
		s.DrawText(right, r.Y, nw, it.Need, pal.Orange, bg, 0)
		right--
	}

	titleW := max(1, right-(r.X+4))
	s.DrawTruncated(r.X+4, r.Y, titleW, it.Title, titleFG, bg, attr)
	s.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "nav_pane", ID: it.Key, Index: idx})
}
