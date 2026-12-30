// Package paint renders the Project Show page's newest-to-oldest dots strip, inline
// filter/grouping chips, multi-column ref-pill cards with pagers, and right-hand preview card.
package paint

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/project/board"
	"ofam.dev/mabuchii/internal/page/project/model"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Strip paints the 2-row header strip:
// Row 0: Newest-to-oldest Project Dots Strip left-to-right + focused dot readout.
// Row 1: Inline motion-focusable filter & grouping pill chips (no modal pickers).
func Strip(scr *render.Screen, area render.Rect, b *board.Board, snap model.Snapshot, pal render.Palette, live bool) {
	if area.W < 16 || area.H < 2 {
		return
	}
	b.Clamp(snap)
	right := area.X + area.W

	// Row 0: Newest -> Oldest dots strip.
	y0, bg0 := area.Y, pal.Bg
	if b.InDots() && live {
		bg0 = pal.FocusBg
		scr.FillRect(render.Rect{X: area.X, Y: y0, W: area.W, H: 1}, ' ', pal.Text, bg0, 0)
		if area.X > 0 {
			scr.SetCell(area.X-1, y0, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg0, Width: 1})
		}
	}
	cx := scr.DrawTruncated(area.X, y0, right-area.X, "RECENT ", pal.Muted, bg0, vt.AttrBold)
	dots := snap.Dots()
	if len(dots) == 0 {
		scr.DrawTruncated(cx, y0, right-cx, "No linked items yet", pal.Muted, bg0, vt.AttrItalic)
	} else {
		dotBudget := right - 26
		if dotBudget < cx+8 {
			dotBudget = right
		}
		start := 0
		if b.InDots() && b.DotIdx() > 6 {
			start = b.DotIdx() - 6
		}
		for i := start; i < len(dots) && cx+4 <= dotBudget; i++ {
			d := dots[i]
			focused := b.InDots() && live && i == b.DotIdx()
			fg, bg, bold := pal.SemanticColor(d.Color()), pal.SurfaceHi, false
			if focused {
				fg, bg, bold = pal.Bg, pal.Focus, true
			}
			cx = scr.DrawBadgeHitZone(cx, y0, dotBudget, d.Icon(), fg, bg, bold, "page", "proj_dot", d.Record().Ref().String(), i) + 1
		}
		readIdx := 0
		if b.InDots() {
			readIdx = b.DotIdx()
		}
		if readIdx < len(dots) && cx+4 < right {
			d := dots[readIdx]
			info := fmt.Sprintf("(%s %s) %s", d.Icon(), d.KindLabel(), d.Title())
			scr.DrawTruncated(cx+1, y0, right-cx-1, info, pal.TextDim, bg0, 0)
		}
	}

	// Row 1: Inline filter & grouping pill chips.
	y1, bg1 := area.Y+1, pal.Bg
	if b.InFilters() && live {
		bg1 = pal.FocusBg
		scr.FillRect(render.Rect{X: area.X, Y: y1, W: area.W, H: 1}, ' ', pal.Text, bg1, 0)
		if area.X > 0 {
			scr.SetCell(area.X-1, y1, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg1, Width: 1})
		}
	}
	cx = area.X
	sepDrawn := false
	for i, c := range b.Chips(snap) {
		if c.IsGroup() && !sepDrawn {
			sepDrawn = true
			cx = scr.DrawTruncated(cx, y1, right-cx, "│ ", pal.Border, bg1, 0)
		}
		if cx+4 >= right {
			break
		}
		active := (!c.IsGroup() && b.FilterKind() == c.ID()) || (c.IsGroup() && b.GroupMode() == c.ID())
		focused := b.InFilters() && live && i == b.ChipIdx()
		hitKind := "proj_filter"
		if c.IsGroup() {
			hitKind = "proj_group"
		}
		if focused {
			cx = scr.DrawBadgeHitZone(cx, y1, right, c.Label(), pal.Bg, pal.Focus, true, "page", hitKind, c.ID(), i) + 1
		} else {
			cx = scr.DrawFilterChipHitZone(cx, y1, right, c.Label(), active, pal, "page", hitKind, c.ID(), i) + 1
		}
	}
}

// Cards paints the scrollable multi-column bordered section cards and the right-hand preview card.
func Cards(scr *render.Screen, area render.Rect, b *board.Board, snap model.Snapshot, pal render.Palette, live bool, emptyMsg string) {
	if area.W < 20 || area.H < 4 {
		return
	}
	b.Clamp(snap)
	secs := snap.Sections()
	if len(secs) == 0 {
		scr.DrawTruncated(area.X, area.Y+1, area.W, emptyMsg, pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	leftRect := area
	var rightRect render.Rect
	if area.W >= 102 {
		previewW := min(44, max(32, area.W/3))
		leftRect = render.Rect{X: area.X, Y: area.Y, W: area.W - previewW - 2, H: area.H}
		rightRect = render.Rect{X: area.X + leftRect.W + 2, Y: area.Y, W: previewW, H: area.H}
	}

	cols := pillColumns(leftRect.W)
	cardHeights, cardTops := make([]int, len(secs)), make([]int, len(secs))
	curY := 0
	for i, sec := range secs {
		cardTops[i] = curY
		rows := max(1, (len(sec.PageItems())+cols-1)/cols)
		h := 3 + rows
		if sec.TotalPages() > 1 {
			h++
		}
		cardHeights[i] = h
		curY += h + 1
	}

	scrollY := b.ScrollY()
	focusY := cardTops[b.SecIdx()] + 2
	if b.OnPager() {
		focusY = cardTops[b.SecIdx()] + cardHeights[b.SecIdx()] - 2
	} else {
		focusY += b.ItemIdx() / cols
	}
	if focusY < scrollY {
		scrollY = max(0, cardTops[b.SecIdx()])
	} else if focusY >= scrollY+leftRect.H-1 {
		scrollY = max(0, focusY-leftRect.H+3)
	}
	scrollY = max(0, min(scrollY, max(0, curY-leftRect.H)))
	b.SetLayout(cols, area.H, scrollY)

	for i, sec := range secs {
		top, h := leftRect.Y+cardTops[i]-scrollY, cardHeights[i]
		if top+h <= leftRect.Y || top >= leftRect.Y+leftRect.H {
			continue
		}
		drawSectionCard(scr, render.Rect{X: leftRect.X, Y: top, W: leftRect.W, H: h}, leftRect, b, sec, i, cols, pal, live)
	}
	if rightRect.W > 0 {
		drawPreviewCard(scr, rightRect, b, snap, pal)
	}
}

func drawSectionCard(scr *render.Screen, r, clip render.Rect, b *board.Board, sec model.Section, secIdx, cols int, pal render.Palette, live bool) {
	secFocused := !b.InStrip() && b.SecIdx() == secIdx
	borderFG := pal.Border
	if secFocused && live {
		borderFG = pal.Focus
	}
	scr.DrawCardBoxHitClipped(r, clip, borderFG, pal.Surface, "page", "sec_card", sec.ID(), secIdx)

	inX, inW := r.X+2, r.W-4
	inRight := inX + inW
	inView := func(y int) bool { return y >= clip.Y && y < clip.Y+clip.H }

	if headY := r.Y + 1; inView(headY) && inW > 4 {
		title := fmt.Sprintf("%s (%d)", sec.Title(), sec.Total())
		tx := scr.DrawTruncated(inX, headY, inW, title, pal.SemanticColor(sec.Tone()), pal.Surface, vt.AttrBold)
		if sec.Subtitle() != "" && tx+3 < inRight {
			scr.DrawTruncated(tx+2, headY, inRight-tx-2, sec.Subtitle(), pal.Muted, pal.Surface, vt.AttrItalic)
		}
	}

	items := sec.PageItems()
	gap := 2
	colW := max(12, (inW-(cols-1)*gap)/cols)
	for idx, it := range items {
		py := r.Y + 2 + idx/cols
		if !inView(py) {
			continue
		}
		px := inX + (idx%cols)*(colW+gap)
		focused := secFocused && !b.OnPager() && b.ItemIdx() == idx
		drawRefPill(scr, px, py, min(inRight, px+colW), it, board.EncodePillIndex(secIdx, idx), focused, live, pal)
	}

	if sec.TotalPages() > 1 {
		if py := r.Y + r.H - 2; inView(py) {
			pagerFocused := secFocused && b.OnPager() && live
			prevFG, prevBG := pal.Cyan, pal.SurfaceHi
			if sec.Page() == 0 {
				prevFG = pal.Muted
			}
			if pagerFocused && b.PagerCol() == 0 {
				prevFG, prevBG = pal.Bg, pal.Focus
			}
			cx := scr.DrawBadgeHitZone(inX, py, inRight, "◀ Prev", prevFG, prevBG, pagerFocused && b.PagerCol() == 0, "page", "pager_prev", sec.ID(), secIdx) + 1
			mid := fmt.Sprintf("Page %d/%d (%d items)", sec.Page()+1, sec.TotalPages(), sec.Total())
			cx = scr.DrawTruncated(cx, py, inRight-cx, mid, pal.TextDim, pal.Surface, 0) + 1
			nextFG, nextBG := pal.Cyan, pal.SurfaceHi
			if sec.Page()+1 >= sec.TotalPages() {
				nextFG = pal.Muted
			}
			if pagerFocused && b.PagerCol() == 1 {
				nextFG, nextBG = pal.Bg, pal.Focus
			}
			scr.DrawBadgeHitZone(cx, py, inRight, "Next ▶", nextFG, nextBG, pagerFocused && b.PagerCol() == 1, "page", "pager_next", sec.ID(), secIdx)
		}
	}
}

func drawRefPill(scr *render.Screen, x, y, maxX int, it model.Item, code int, focused, live bool, pal render.Palette) {
	w := maxX - x
	if w < 6 {
		return
	}
	bg, fg := pal.SurfaceHi, pal.SemanticColor(it.Color())
	if it.Done() {
		fg, bg = pal.Muted, pal.Surface
	}
	if focused && live {
		fg, bg = pal.Bg, pal.Focus
	}
	prefix := "  "
	if it.Starred() {
		prefix = "★ "
	}
	label := prefix + it.PillLabel()
	if it.Badge() != "" && w > 22 {
		bw := runewidth.StringWidth(it.Badge()) + 2
		label = render.Truncate(label, max(8, w-bw-2)) + " " + it.Badge()
	} else {
		label = render.Truncate(label, max(4, w-2))
	}
	scr.DrawBadgeHitZone(x, y, maxX, label, fg, bg, focused, "page", "pill", it.Key(), code)
	if it.Done() && !focused {
		scr.DrawTruncated(x+1, y, max(1, w-2), label, fg, bg, vt.AttrItalic|vt.AttrStrike)
	}
}

func drawPreviewCard(scr *render.Screen, r render.Rect, b *board.Board, snap model.Snapshot, pal render.Palette) {
	scr.DrawCardBoxHitClipped(r, r, pal.Border, pal.Surface, "page", "preview_card", "preview", 0)
	inX, inW := r.X+2, r.W-4
	inRight, bottom := inX+inW, r.Y+r.H-1
	if inW < 8 {
		return
	}
	it, ok := b.FocusedItem(snap)
	if !ok {
		scr.DrawTruncated(inX, r.Y+1, inW, "No item selected", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	y := r.Y + 1
	scr.DrawTruncated(inX, y, inW, it.Title(), pal.Text, pal.Surface, vt.AttrBold)
	y++
	meta := "(" + strings.TrimSpace(it.Icon()+" "+it.KindLabel()) + ")"
	if it.Badge() != "" {
		meta += " · " + it.Badge()
	}
	if it.IsOfficial() {
		meta += " · Official"
	} else if it.IsSuggested() {
		meta += " · Suggested"
	}
	if y < bottom {
		scr.DrawTruncated(inX, y, inW, meta, pal.SemanticColor(it.Color()), pal.Surface, 0)
		y += 2
	}
	if y < bottom {
		cx := scr.DrawBadgeHitZone(inX, y, inRight, "Open", pal.Cyan, pal.SurfaceHi, false, "page", "act_open", it.Key(), 0) + 1
		if it.IsDir() {
			lbl := "→ Base"
			if it.IsBaseDir() {
				lbl = "→ Sparse"
			}
			cx = scr.DrawBadgeHitZone(cx, y, inRight, lbl, pal.Amber, pal.SurfaceHi, false, "page", "act_dir_toggle", it.DirPath(), 0) + 1
			if !it.IsCWD() && cx+8 < inRight {
				scr.DrawBadgeHitZone(cx, y, inRight, "Set CWD", pal.Emerald, pal.SurfaceHi, false, "page", "act_dir_cwd", it.DirPath(), 0)
			}
		} else if it.IsOfficial() || it.IsSuggested() {
			lbl := "★ Official"
			if it.IsOfficial() {
				lbl = "Demote"
			}
			cx = scr.DrawBadgeHitZone(cx, y, inRight, lbl, pal.Emerald, pal.SurfaceHi, false, "page", "act_official", it.Key(), 0) + 1
			if cx+8 < inRight {
				scr.DrawBadgeHitZone(cx, y, inRight, "Dismiss", pal.Rose, pal.SurfaceHi, false, "page", "act_dismiss", it.Key(), 0)
			}
		} else if it.IsDismissed() {
			scr.DrawBadgeHitZone(cx, y, inRight, "Restore", pal.Emerald, pal.SurfaceHi, false, "page", "act_restore", it.Key(), 0)
		}
		y += 2
	}
	if loc := cmp.Or(it.DirPath(), strings.TrimSpace(it.Record().StringProp("path")), strings.TrimSpace(it.Record().StringProp("url"))); loc != "" && y < bottom {
		scr.DrawTruncated(inX, y, inW, loc, pal.TextDim, pal.Surface, 0)
		y += 2
	}
	if body := strings.TrimSpace(previewBody(it.Record())); body != "" && y < bottom {
		for _, line := range render.Wrap(body, inW) {
			if y >= bottom {
				break
			}
			scr.DrawTruncated(inX, y, inW, line, pal.Text, pal.Surface, 0)
			y++
		}
	}
}

func previewBody(rec domain.Record) string {
	return cmp.Or(rec.StringProp("body"), rec.StringProp("summary"), rec.StringProp("description"), rec.StringProp("reason"), rec.StringProp("path"), rec.StringProp("url"))
}

func pillColumns(w int) int {
	switch {
	case w >= 106:
		return 3
	case w >= 56:
		return 2
	default:
		return 1
	}
}
