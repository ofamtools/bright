package checklists

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// Draw paints the Checklists page (sidebar + Tasks-style items outliner, collapsing
// cleanly on narrow viewports or when ui.checklists_split is false). It changes nothing on p.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 20 || r.H < 6 {
		return
	}

	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	base := p.baseItemsFor(active, s)
	fv := p.foldViewFor(active, base, s)
	items := fv.rows()
	listsFocused := p.isListsFocused(lists)
	split := p.canSplit(s, r.W)

	// Top header strip
	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	hx := r.X + 2
	maxX := r.X + r.W - 2
	hx = c.Screen.DrawBadge(hx, r.Y, maxX, "☑ CHECKLISTS", pal.Bg, pal.Emerald, true) + 2
	if hasList {
		titleLabel := ChecklistTitle(active)
		hx = c.Screen.DrawTruncated(hx, r.Y, min(28, max(0, maxX-hx)), titleLabel, pal.Text, pal.Surface, vt.AttrBold) + 2
	}
	hints := "N new list · S states · o item · tab/S-tab indent · space cycle · za fold · h/l panel"
	if !split {
		if listsFocused {
			hints = "N new · r rename · S states · enter/l items"
		} else {
			hints = "o item · tab indent · space cycle · za fold · S states · h lists"
		}
	}
	if hasList {
		maxX = page.DrawRightDots(c.Screen, hx+12, maxX, r.Y, active, pal.Surface, pal, s)
	}
	if hx < maxX {
		c.Screen.DrawTruncated(hx, r.Y, max(0, maxX-hx), hints, pal.Muted, pal.Surface, 0)
	}

	body := render.Rect{X: r.X + 1, Y: r.Y + 2, W: max(1, r.W-2), H: max(1, r.H-2)}
	if split {
		leftW := max(24, min(38, body.W*34/100))
		rightX := body.X + leftW + 2
		rightW := max(20, body.W-leftW-2)
		leftRect := render.Rect{X: body.X, Y: body.Y, W: leftW, H: body.H}
		rightRect := render.Rect{X: rightX, Y: body.Y, W: rightW, H: body.H}

		p.drawListsSidebar(c, leftRect, lists, active, listsFocused, s)
		c.Screen.DrawVLine(body.X+leftW+1, body.Y, body.H, pal.Border, pal.Bg)
		p.drawItemsPanel(c, rightRect, active, hasList, items, fv, !listsFocused, s)
		return
	}

	if listsFocused || !hasList {
		p.drawListsSidebar(c, body, lists, active, true, s)
	} else {
		p.drawItemsPanel(c, body, active, hasList, items, fv, true, s)
	}
}

func (p *Page) drawListsSidebar(c page.Canvas, r render.Rect, lists []domain.Record, active domain.Record, focused bool, s page.Snapshot) {
	pal := c.Palette
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "lists"})

	hdrFG := pal.TextDim
	hdrLabel := fmt.Sprintf("LISTS (%d)", len(lists))
	if focused && c.Live {
		hdrFG = pal.Emerald
		hdrLabel = fmt.Sprintf("▸ LISTS (%d)", len(lists))
	}
	c.Screen.DrawTruncated(r.X+1, r.Y, max(1, r.W-2), hdrLabel, hdrFG, pal.Bg, vt.AttrBold)
	c.Screen.DrawHLine(r.X, r.Y+1, r.W, pal.Border, pal.Bg)

	y := r.Y + 2
	availH := max(1, r.H-2)
	if len(lists) == 0 {
		c.Screen.DrawTruncated(r.X+1, y+1, max(1, r.W-2), "No checklists yet.", pal.Muted, pal.Bg, vt.AttrItalic)
		c.Screen.DrawTruncated(r.X+1, y+2, max(1, r.W-2), "Press N to create one.", pal.TextDim, pal.Bg, 0)
		return
	}

	view := p.listCursor
	view.SettleWithScrolloff(len(lists), availH, p.scrolloff)
	cur := view.At(len(lists))
	start := view.Top()
	rendered := 0

	for i := start; i < len(lists) && y < r.Y+r.H; i++ {
		cl := lists[i]
		rendered++
		isCur := i == cur
		isActive := cl.ID == active.ID
		selFocused := isCur && focused && p.editing != editListStates && c.Live
		editing := p.editing == editListTitle && p.editID == cl.ID && c.Live
		starred := cl.BoolProp("starred") || (s != nil && s.Starred(cl))

		bg := pal.Bg
		if selFocused {
			bg = pal.FocusBg
		} else if isActive {
			bg = pal.Surface
		}
		if bg != pal.Bg {
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
		}
		if selFocused {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		} else if isActive {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▸', FG: pal.Emerald, BG: bg, Width: 1})
		}

		gx := c.Screen.DrawStarGutter(r.X+1, y, starred, bg, pal)
		c.Screen.MarkRecord(cl, render.Rect{X: r.X, Y: y, W: r.W, H: 1})
		c.Screen.DrawText(gx, y, 2, "☑ ", pal.Emerald, bg, vt.AttrBold)
		titleX := gx + 2

		done, total := p.progressFor(cl, s)
		states := ParseStates(cl)
		rightEnd := r.X + r.W - 1
		if !editing {
			meta := ""
			metaCol := pal.Muted
			if total > 0 {
				meta = fmt.Sprintf("%d/%d", done, total)
				if done == total {
					metaCol = pal.Emerald
				} else {
					metaCol = pal.Cyan
				}
			}
			if HasCustomStates(states) {
				badge := fmt.Sprintf("%ds", len(states))
				if meta != "" {
					meta = meta + " · " + badge
				} else {
					meta = badge
					metaCol = pal.Violet
				}
			}
			if meta != "" {
				mw := runewidth.StringWidth(meta)
				if rightEnd-mw-1 > titleX+6 {
					rightEnd -= mw + 1
					c.Screen.DrawText(rightEnd+1, y, mw, meta, metaCol, bg, 0)
				}
			}
		}

		titleW := max(1, rightEnd-titleX)
		if editing {
			text := p.editBuf.String()
			if text == "" {
				c.Screen.DrawTruncated(titleX, y, titleW, untitledChecklistLabel, pal.Muted, bg, vt.AttrItalic)
				c.Screen.SetCursor(titleX, y, true)
			} else {
				lines, _, curCol := render.WrapCells(text, p.editBuf.Cursor(), titleW)
				line := ""
				if len(lines) > 0 {
					line = lines[0]
				}
				c.Screen.DrawText(titleX, y, titleW, line, pal.Emerald, bg, vt.AttrBold)
				c.Screen.SetCursor(titleX+min(curCol, max(titleW-1, 0)), y, true)
			}
		} else {
			label := ChecklistTitle(cl)
			titleFG, titleAttr := render.StarredText(starred, pal.Text, 0, pal)
			if IsChecklistUnnamed(cl) {
				titleFG = pal.Muted
				titleAttr = vt.AttrItalic
			}
			if selFocused {
				titleFG = pal.Text
				titleAttr = vt.AttrBold
			} else if isActive {
				titleAttr |= vt.AttrBold
			}
			titleEnd := page.DrawRightDots(c.Screen, titleX+8, titleX+titleW, y, cl, bg, pal, s)
			c.Screen.DrawTruncated(titleX, y, max(4, titleEnd-titleX), label, titleFG, bg, titleAttr)
		}

		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: "page", Kind: "list_row", ID: cl.ID, Index: i,
		})
		y++
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y, start, rendered, len(lists), pal, pal.Bg)
}

type itemOutlineLayout struct {
	kind         outlineNodeKind
	foldX        int
	glyphX       int
	markerW      int
	textX        int
	textW        int
	pill         string
	pillX        int
	foldBadge    string
	foldBadgeX   int
	lines        []string
	truncate     bool
	overflowLine bool
	curRow       int
	curCol       int
}

// itemRowGeometry places the fold mark, the state mark and the text of an item's row, and
// returns the column where the row ends.
func itemRowGeometry(r render.Rect, it domain.Record, fv itemFoldView, outline, folding bool) (itemOutlineLayout, int) {
	depth := itemTreeDepth(it, fv)
	kind := nodeKindFor(depth, fv.hasChildren(it.ID), outline)
	foldW := 0
	if folding && fv.hasTree() {
		foldW = 2
	}
	foldX := r.X + 1 + render.StarGutterWidth + outlineIndent(depth, kind, max(0, r.W-26))
	glyphX := foldX + foldW
	markerW := outlineMarkerWidth(kind)
	return itemOutlineLayout{kind: kind, foldX: foldX, glyphX: glyphX, markerW: markerW, textX: glyphX + markerW}, r.X + r.W - 1
}

func (p *Page) layoutItemRow(r render.Rect, it domain.Record, fv itemFoldView, states []string, outline, folding, selected, editing, wrap, keepSpacers bool, maxLines int, pills refpill.Set) itemOutlineLayout {
	lay, end := itemRowGeometry(r, it, fv, outline, folding)
	textX := lay.textX

	if editing {
		lay.textW = max(1, end-textX)
		lay.lines, lay.curRow, lay.curCol = render.WrapCells(p.editBuf.String(), p.editBuf.Cursor(), lay.textW)
		return lay
	}

	rightEnd := end
	state := EffectiveState(it, states)
	isFinal := IsFinalState(state, states)
	blank := keepSpacers && isBlankSpacerItem(it)
	if !blank && (HasCustomStates(states) || (!isFinal && !strings.EqualFold(state, "open"))) {
		cand := "[" + state + "]"
		pw := runewidth.StringWidth(cand)
		if rightEnd-pw-1 > textX+6 {
			rightEnd -= pw + 1
			lay.pill = cand
			lay.pillX = rightEnd + 1
		}
	}

	if folding && p.isCollapsed(it.ID) {
		if hidden := fv.descendantCount(it.ID); hidden > 0 {
			lbl := fmt.Sprintf("(+%d)", hidden)
			lw := runewidth.StringWidth(lbl)
			if rightEnd-lw-1 > textX+6 {
				rightEnd -= lw + 1
				lay.foldBadge = lbl
				lay.foldBadgeX = rightEnd + 1
			}
		}
	}

	lay.textW = max(1, rightEnd-textX)
	lay.lines, lay.truncate, lay.overflowLine = itemDisplayLines(it, pills, lay.textW, selected, wrap, keepSpacers, maxLines)
	return lay
}

func (p *Page) measureItemOutline(r render.Rect, active domain.Record, items []domain.Record, curIdx int, fv itemFoldView, folding, itemsFocused bool, s page.Snapshot) ([]outlineSpan, int, int) {
	states := ParseStates(active)
	outline := isOutlineLayout(s)
	rootSpacing := checklistsRootSpacing(s)
	wrap := itemsWrapEnabled(s)
	keepSpacers := checklistsKeepSpacersEnabled(s)
	maxLines := itemsExpandMaxLines(s)
	pills := refpill.For(s)
	caretRow := 0
	spans, total := computeOutlineSpans(
		len(items),
		func(i int) int {
			if fv.isDoneDividerBefore(i) {
				return doneDividerLines
			}
			if outlineGapBefore(items, fv, outline, rootSpacing, i) {
				return 1
			}
			return 0
		},
		func(i int) int {
			it := items[i]
			selected := i == curIdx && itemsFocused
			editing := p.editing == editItemText && p.editID == it.ID
			lay := p.layoutItemRow(r, it, fv, states, outline, folding, selected, editing, wrap, keepSpacers, maxLines, pills)
			if editing {
				caretRow = lay.curRow
			}
			return max(1, len(lay.lines))
		},
	)
	return spans, total, caretRow
}

func (p *Page) drawItemsPanel(c page.Canvas, r render.Rect, active domain.Record, hasList bool, items []domain.Record, fv itemFoldView, focused bool, s page.Snapshot) {
	pal := c.Palette
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "items"})

	if !hasList {
		c.Screen.DrawTruncated(r.X+1, r.Y+1, max(1, r.W-2), "Create your first checklist with N.", pal.Text, pal.Bg, vt.AttrBold)
		c.Screen.DrawTruncated(r.X+1, r.Y+3, max(1, r.W-2), "Checklists can be named or left untitled, and each list defines its own custom states (press S).", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	states := ParseStates(active)
	done, total := p.progressFor(active, s)
	y := r.Y

	// Header row 1: Active checklist title + progress count
	titlePrefix := "☑ "
	if focused && c.Live {
		titlePrefix = "▸ ☑ "
	}
	titleText := titlePrefix + ChecklistTitle(active)
	progText := fmt.Sprintf("%d/%d %s", done, total, states[len(states)-1])
	if total == 0 {
		progText = "0 items"
	}
	progW := runewidth.StringWidth(progText)
	titleW := max(8, r.W-progW-3)
	c.Screen.DrawTruncated(r.X+1, y, titleW, titleText, pal.Text, pal.Bg, vt.AttrBold)
	progCol := pal.Muted
	if total > 0 && done == total {
		progCol = pal.Emerald
	} else if total > 0 {
		progCol = pal.Cyan
	}
	if r.W > progW+4 {
		c.Screen.DrawText(r.X+r.W-progW-1, y, progW, progText, progCol, pal.Bg, vt.AttrBold)
	}
	y++

	// Header row 2: Per-list custom state pipeline strip (or inline states editor)
	if p.editing == editListStates && c.Live {
		p.drawStatesEditor(c, render.Rect{X: r.X, Y: y, W: r.W, H: 2})
		y += 2
	} else {
		p.drawStatePipeline(c, r.X+1, y, max(1, r.W-2), states)
		y++
	}

	c.Screen.DrawHLine(r.X, y, r.W, pal.Border, pal.Bg)
	y++

	listRect := render.Rect{X: r.X, Y: y, W: r.W, H: max(1, r.Y+r.H-y)}
	if len(items) == 0 {
		c.Screen.DrawTruncated(listRect.X+2, listRect.Y+1, max(1, listRect.W-3), "No items yet. Press o or enter to add an item.", pal.Muted, pal.Bg, vt.AttrItalic)
		c.Screen.DrawTruncated(listRect.X+2, listRect.Y+2, max(1, listRect.W-3), "Press S to customize states for this checklist (e.g. todo, doing, blocked, done).", pal.TextDim, pal.Bg, 0)
		return
	}

	folding := checklistsFoldingEnabled(s)
	outline := isOutlineLayout(s)
	wrap := itemsWrapEnabled(s)
	keepSpacers := checklistsKeepSpacersEnabled(s)
	maxLines := itemsExpandMaxLines(s)
	pills := refpill.For(s)
	gutterStyled := checklistsGutterStylingEnabled(s)
	strikeDone := checklistsDoneStrikethroughEnabled(s)
	focusPlain := checklistsFocusPlainTitleEnabled(s)

	curIdx := p.itemCursor.At(len(items))
	spans, _, caretRow := p.measureItemOutline(listRect, active, items, curIdx, fv, folding, focused && c.Live, s)

	winTop := p.oScroll.topLine()
	if curIdx >= 0 && curIdx < len(items) && p.editing == editItemText && p.editID == items[curIdx].ID && c.Live {
		caretLine := spans[curIdx].start + caretRow
		if caretLine < winTop {
			winTop = caretLine
		} else if caretLine >= winTop+listRect.H {
			winTop = caretLine - listRect.H + 1
		}
	}

	var sticky []int
	if checklistsStickyAncestors(s) && c.Live && p.editing != editListStates {
		sticky = computeStickyAncestors(items, spans, fv, curIdx, winTop, listRect.H)
	}
	contentTop := winTop + len(sticky)
	winEnd := winTop + listRect.H
	firstRow := -1
	rendered := 0

	for si, ancIdx := range sticky {
		drawStickyRow(c.Screen, listRect.X, listRect.Y+si, listRect.W, max(0, listRect.W-26), outline, folding, items[ancIdx], states, fv, pal.Surface, pal)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: listRect.X, Y: listRect.Y + si, W: listRect.W, H: 1},
			Scope: "page", Kind: "item_row", ID: items[ancIdx].ID, Index: ancIdx,
		})
	}

	if splitIdx := fv.doneSplitIndex(); splitIdx > 0 && splitIdx < len(spans) {
		divVY := spans[splitIdx].start - doneDividerRowOffset
		if divVY >= contentTop && divVY < winEnd {
			ry := listRect.Y + (divVY - winTop)
			drawDoneSectionDivider(c.Screen, listRect.X+1, ry, max(0, listRect.W-2), fv.doneCount(), states[len(states)-1], pal.Bg, pal)
		}
	}

	for i, it := range items {
		sp := spans[i]
		if sp.end <= contentTop {
			continue
		}
		if sp.start >= winEnd {
			break
		}
		if firstRow < 0 {
			firstRow = i
		}
		rendered++

		isCur := i == curIdx
		selFocused := isCur && focused && p.editing != editListStates && c.Live
		editing := p.editing == editItemText && p.editID == it.ID && c.Live
		starred := it.BoolProp("starred") || (s != nil && s.Starred(it))
		blankSpacer := !editing && keepSpacers && isBlankSpacerItem(it)

		bg := pal.Bg
		if selFocused {
			bg = pal.FocusBg
		} else if isCur {
			bg = pal.Surface
		}

		lay := p.layoutItemRow(listRect, it, fv, states, outline, folding, selFocused, editing, wrap, keepSpacers, maxLines, pills)
		state := EffectiveState(it, states)
		st := resolveItemStyle(lay.kind, state, states, starred, selFocused, editing, strikeDone, focusPlain, pal)

		for li := range lay.lines {
			vy := sp.start + li
			if vy < contentTop || vy >= winEnd {
				continue
			}
			ry := listRect.Y + (vy - winTop)
			if bg != pal.Bg {
				c.Screen.FillRect(render.Rect{X: listRect.X, Y: ry, W: listRect.W, H: 1}, ' ', pal.Text, bg, 0)
			}
			if selFocused {
				c.Screen.SetCell(listRect.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			} else if gutterStyled && !blankSpacer && st.barRune != 0 {
				if li == 0 {
					c.Screen.DrawText(listRect.X, ry, 1, string(st.barRune), st.barFG, bg, st.barAttr)
				} else {
					c.Screen.DrawText(listRect.X, ry, 1, "▏", st.barFG, bg, vt.AttrDim)
				}
			}

			c.Screen.DrawStarGutter(listRect.X+1, ry, starred && li == 0, bg, pal)

			if blankSpacer {
				if li == 0 && folding && fv.hasTree() && fv.hasChildren(it.ID) {
					if p.isCollapsed(it.ID) {
						c.Screen.DrawText(lay.foldX, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(lay.foldX, ry, 2, "▾", pal.Muted, bg, 0)
					}
				}
				continue
			}

			if li == 0 {
				c.Screen.MarkRecord(it, render.Rect{X: listRect.X, Y: ry, W: listRect.W, H: 1})
				if folding && fv.hasTree() && fv.hasChildren(it.ID) {
					if p.isCollapsed(it.ID) {
						c.Screen.DrawText(lay.foldX, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(lay.foldX, ry, 2, "▾", pal.Muted, bg, 0)
					}
				}
				c.Screen.DrawText(lay.glyphX, ry, lay.markerW, st.marker, st.markerFG, bg, st.markerAttr)
				if lay.foldBadge != "" {
					c.Screen.DrawText(lay.foldBadgeX, ry, runewidth.StringWidth(lay.foldBadge), lay.foldBadge, pal.Cyan, bg, vt.AttrBold)
				}
				if lay.pill != "" {
					_, pillCol, _, _ := StateVisual(state, states, pal)
					pillCol = nonFocusGutterColor(pillCol, pal)
					pillAttr := vt.Attr(0)
					if selFocused {
						pillAttr = vt.AttrBold
					}
					c.Screen.DrawText(lay.pillX, ry, runewidth.StringWidth(lay.pill), lay.pill, pillCol, bg, pillAttr)
				}
			}

			if editing {
				c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], pal.Emerald, bg, vt.AttrBold)
				if li == lay.curRow {
					c.Screen.SetCursor(lay.textX+min(lay.curCol, max(lay.textW-1, 0)), ry, true)
				}
			} else if lay.overflowLine && li == len(lay.lines)-1 {
				c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], pal.Muted, bg, vt.AttrItalic)
			} else if refpill.Has(lay.lines[li]) {
				look := refpill.Look{FG: st.titleFG, BG: bg, Attrs: st.titleAttr, Live: selFocused, Cut: lay.truncate, Scope: "page"}
				pills.Draw(c.Screen, lay.textX, ry, lay.textW, lay.lines[li], look, pal)
			} else if lay.truncate {
				c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], st.titleFG, bg, st.titleAttr)
			} else {
				c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], st.titleFG, bg, st.titleAttr)
			}
		}

		if visStart, visEnd := max(sp.start, contentTop), min(sp.end, winEnd); visStart < visEnd {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: listRect.X, Y: listRect.Y + (visStart - winTop), W: listRect.W, H: visEnd - visStart},
				Scope: "page", Kind: "item_row", ID: it.ID, Index: i,
			})
		}
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y, max(0, firstRow), rendered, len(items), pal, pal.Bg)
}

func (p *Page) drawStatePipeline(c page.Canvas, x, y, w int, states []string) {
	pal := c.Palette
	maxX := x + w
	cx := c.Screen.DrawText(x, y, min(8, w), "States: ", pal.Muted, pal.Bg, 0)
	for i, st := range states {
		if cx >= maxX-2 {
			break
		}
		if i > 0 {
			cx = c.Screen.DrawText(cx, y, max(0, maxX-cx), " → ", pal.Border, pal.Bg, 0)
		}
		glyph, col, _, _ := StateVisual(st, states, pal)
		part := glyph + " " + st
		cx = c.Screen.DrawTruncated(cx, y, max(0, maxX-cx), part, col, pal.Bg, 0)
	}
	if cx+10 < maxX {
		c.Screen.DrawTruncated(cx+2, y, maxX-cx-2, "(S edit)", pal.Muted, pal.Bg, vt.AttrItalic)
	}
}

func (p *Page) drawStatesEditor(c page.Canvas, r render.Rect) {
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.SurfaceHi, 0)
	c.Screen.SetCell(r.X, r.Y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.SurfaceHi, Width: 1})
	c.Screen.SetCell(r.X, r.Y+1, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.SurfaceHi, Width: 1})

	label := "States (comma-separated): "
	lx := c.Screen.DrawText(r.X+2, r.Y, max(1, r.W-3), label, pal.Amber, pal.SurfaceHi, vt.AttrBold)
	inputW := max(1, r.X+r.W-lx-1)
	lines, _, curCol := render.WrapCells(p.editBuf.String(), p.editBuf.Cursor(), inputW)
	line := ""
	if len(lines) > 0 {
		line = lines[0]
	}
	c.Screen.DrawText(lx, r.Y, inputW, line, pal.Emerald, pal.SurfaceHi, vt.AttrBold)
	c.Screen.SetCursor(lx+min(curCol, max(inputW-1, 0)), r.Y, true)

	c.Screen.DrawTruncated(r.X+2, r.Y+1, max(1, r.W-3), "e.g. todo, doing, blocked, done · enter save · esc cancel", pal.Muted, pal.SurfaceHi, vt.AttrItalic)
}
