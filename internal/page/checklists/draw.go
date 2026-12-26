package checklists

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// Draw paints the Checklists page (sidebar + items outliner, collapsing cleanly on
// narrow viewports or when ui.checklists_split is false). It changes nothing on p.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 20 || r.H < 6 {
		return
	}

	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	items := p.itemsFor(active, s)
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
	hints := "N new list · S states · o item · space cycle · s pick · tab switch"
	if !split {
		if listsFocused {
			hints = "N new · r rename · S states · enter/tab items"
		} else {
			hints = "o item · space cycle · S states · tab lists"
		}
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
		p.drawItemsPanel(c, rightRect, active, hasList, items, !listsFocused, s)
		return
	}

	if listsFocused || !hasList {
		p.drawListsSidebar(c, body, lists, active, true, s)
	} else {
		p.drawItemsPanel(c, body, active, hasList, items, true, s)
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
		c.Screen.DrawText(gx, y, 2, "☑ ", pal.Emerald, bg, vt.AttrBold)
		titleX := gx + 2

		done, total := p.progressFor(cl, s)
		states := ParseStates(cl)
		rightEnd := r.X + r.W - 1
		if !editing {
			// Right-side metadata: progress (done/total) + custom state count when >2 states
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
			c.Screen.DrawTruncated(titleX, y, titleW, label, titleFG, bg, titleAttr)
		}

		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: "page", Kind: "list_row", ID: cl.ID, Index: i,
		})
		y++
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y, start, rendered, len(lists), pal, pal.Bg)
}

func (p *Page) drawItemsPanel(c page.Canvas, r render.Rect, active domain.Record, hasList bool, items []domain.Record, focused bool, s page.Snapshot) {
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

	availH := max(1, r.Y+r.H-y)
	if len(items) == 0 {
		c.Screen.DrawTruncated(r.X+2, y+1, max(1, r.W-3), "No items yet. Press o or enter to add an item.", pal.Muted, pal.Bg, vt.AttrItalic)
		c.Screen.DrawTruncated(r.X+2, y+2, max(1, r.W-3), "Press S to customize states for this checklist (e.g. todo, doing, blocked, done).", pal.TextDim, pal.Bg, 0)
		return
	}

	byID := make(map[string]domain.Record, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	view := p.itemCursor
	view.SettleWithScrolloff(len(items), availH, p.scrolloff)
	cur := view.At(len(items))
	start := view.Top()
	rendered := 0
	customNames := HasCustomStates(states)

	for i := start; i < len(items) && y < r.Y+r.H; i++ {
		it := items[i]
		rendered++
		isCur := i == cur
		selFocused := isCur && focused && p.editing != editListStates && c.Live
		editing := p.editing == editItemText && p.editID == it.ID && c.Live
		starred := it.BoolProp("starred") || (s != nil && s.Starred(it))

		state := EffectiveState(it, states)
		glyph, glyphCol, isFinal, _ := StateVisual(state, states, pal)
		depth := itemDepth(it, byID)
		indent := (depth - 1) * 2

		bg := pal.Bg
		if selFocused {
			bg = pal.FocusBg
		} else if isCur {
			bg = pal.Surface
		}
		if bg != pal.Bg {
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
		}
		if selFocused {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		gx := c.Screen.DrawStarGutter(r.X+1, y, starred, bg, pal)
		ix := gx + indent
		if depth > 1 && ix >= gx+2 {
			c.Screen.DrawText(ix-2, y, 2, "└ ", pal.Border, bg, 0)
		}
		c.Screen.DrawText(ix, y, 2, glyph+" ", glyphCol, bg, vt.AttrBold)
		textX := ix + 2

		rightEnd := r.X + r.W - 1
		// Show crisp [state] pill for every intermediate state, unknown state, or custom-named list
		showPill := !editing && (customNames || (!isFinal && !strings.EqualFold(state, "open")))
		if showPill {
			pill := "[" + state + "]"
			pw := runewidth.StringWidth(pill)
			if rightEnd-pw-1 > textX+6 {
				rightEnd -= pw + 1
				pillCol := glyphCol
				if selFocused {
					c.Screen.DrawText(rightEnd+1, y, pw, pill, pillCol, bg, vt.AttrBold)
				} else {
					c.Screen.DrawText(rightEnd+1, y, pw, pill, pillCol, bg, 0)
				}
			}
		}

		textW := max(1, rightEnd-textX)
		if editing {
			lines, _, curCol := render.WrapCells(p.editBuf.String(), p.editBuf.Cursor(), textW)
			line := ""
			if len(lines) > 0 {
				line = lines[0]
			}
			c.Screen.DrawText(textX, y, textW, line, pal.Emerald, bg, vt.AttrBold)
			c.Screen.SetCursor(textX+min(curCol, max(textW-1, 0)), y, true)
		} else {
			label := ItemTitle(it)
			titleFG, titleAttr := render.StarredText(starred, pal.Text, 0, pal)
			if isFinal && !selFocused {
				titleFG = pal.Muted
				titleAttr = vt.AttrItalic | vt.AttrStrike
			} else if selFocused {
				titleFG = pal.Text
				titleAttr = vt.AttrBold
			}
			c.Screen.DrawTruncated(textX, y, textW, label, titleFG, bg, titleAttr)
		}

		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: "page", Kind: "item_row", ID: it.ID, Index: i,
		})
		y++
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y, start, rendered, len(items), pal, pal.Bg)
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
