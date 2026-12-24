package data

import (
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	nounsTop = 3 // lines above the first noun
	rowsTop  = 5 // lines above the first record
)

// split divides the width into the noun list and the table. It is false when the area is
// too small to draw.
func split(w, h int) (side, table int, ok bool) {
	side = 24
	if w < 70 {
		side = 18
	}
	return side, w - side - 4, w >= 40 && h >= 10
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sideW, tableW, ok := split(c.Area.W, c.Area.H)
	if !ok {
		return
	}
	r := c.Area
	schemas := map[string]domain.NounSchema{}
	for _, sc := range s.Schemas() {
		schemas[sc.Kind] = sc
	}
	p.drawNouns(c, render.Rect{X: r.X, Y: r.Y, W: sideW, H: r.H}, schemas, s)
	p.drawTable(c, render.Rect{X: r.X + sideW + 2, Y: r.Y, W: tableW, H: r.H}, schemas[p.kind(s)], s)
}

func (p *Page) drawNouns(c page.Canvas, r render.Rect, schemas map[string]domain.NounSchema, s page.Snapshot) {
	pal, sideW := c.Palette, r.W
	focused := c.Live && p.nounsFocus
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "nouns",
	})
	divCol := pal.Border
	if c.Live {
		divCol = pal.Focus
	}
	c.Screen.DrawVLine(r.X+sideW-1, r.Y, r.H, divCol, pal.Surface)

	sy := r.Y + 1
	if focused {
		c.Screen.DrawBadge(r.X+1, sy, r.X+sideW-1, "NOUNS · FOCUSED", pal.Bg, pal.Focus, true)
	} else {
		c.Screen.DrawText(r.X+2, sy, sideW-3, "NOUNS  (h focus)", pal.Muted, pal.Surface, vt.AttrBold)
	}
	sy = r.Y + nounsTop

	allKinds := kinds(s)
	cur := p.nouns.At(len(allKinds))
	for i := p.nouns.Top(); i < len(allKinds); i++ {
		if sy >= r.Y+r.H-1 {
			break
		}
		k := allKinds[i]
		selected := i == cur
		bg := pal.Surface
		fg := pal.TextDim
		if selected {
			bg = pal.SurfaceHi
			if focused {
				bg = pal.FocusBg
			}
			fg = pal.Text
			c.Screen.FillRect(render.Rect{X: r.X, Y: sy, W: sideW - 1, H: 1}, ' ', fg, bg, 0)
			if focused {
				c.Screen.SetCell(r.X, sy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		icon := "◆"
		col := pal.Accent
		if sc, ok := schemas[k]; ok {
			if sc.Icon != "" {
				icon = sc.Icon
			}
			col = pal.SemanticColor(sc.Color)
		}
		c.Screen.DrawText(r.X+2, sy, 2, icon, col, bg, vt.AttrBold)
		c.Screen.DrawTruncated(r.X+4, sy, sideW-10, k, fg, bg, 0)
		cntStr := strconv.Itoa(s.Count(k))
		c.Screen.DrawText(r.X+sideW-len(cntStr)-2, sy, len(cntStr)+1, cntStr, pal.Muted, bg, 0)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: sy, W: sideW - 1, H: 1},
			Scope: "page",
			Kind:  "noun",
			ID:    k,
			Index: i,
		})
		sy++
	}
}

func (p *Page) drawTable(c page.Canvas, r render.Rect, sc domain.NounSchema, s page.Snapshot) {
	pal, tblX, tblW := c.Palette, r.X, r.W
	focused := c.Live && !p.nounsFocus
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "table",
	})
	y := r.Y + 1

	kind := p.kind(s)
	rows, tr, mode, hasTree := p.displayRows(s)
	scope := p.activeScope(s)
	activeScope, hasActiveScope := page.ActiveScope(s)
	scopedNoun := hasActiveScope && !isScopeExemptNoun(kind)
	filter := strings.TrimSpace(p.search.Text())
	hdr := fmt.Sprintf("%s %s (%d records)", sc.Icon, kind, len(rows))
	if filter != "" {
		hdr = fmt.Sprintf("%s %s (%d/%d matching)", sc.Icon, kind, len(rows), s.Count(kind))
	} else if scopedNoun {
		hdr = fmt.Sprintf("%s %s (%d/%d in scope)", sc.Icon, kind, len(rows), s.Count(kind))
	}
	hx := tblX
	scopeLabel := strings.ToUpper(scope)
	if scope == scopeColumn {
		scopeLabel = "COL"
	}
	viewLabel := "TABLE"
	if mode == "tree" {
		viewLabel = "TREE"
	}
	if focused {
		badge := scopeLabel + " · FOCUSED"
		if mode == "tree" {
			badge = "TREE · " + badge
		}
		hx = c.Screen.DrawBadge(tblX, y, tblX+tblW, badge, pal.Bg, pal.Focus, true) + 2
	} else if hasTree {
		hx = c.Screen.DrawBadge(tblX, y, tblX+tblW, viewLabel, pal.Bg, pal.Cyan, true) + 2
	}
	if hasActiveScope {
		hx = drawScopeBadge(c.Screen, hx, y, tblX+tblW, activeScope, pal) + 2
	}
	if filter != "" {
		hx = c.Screen.DrawBadge(hx, y, tblX+tblW, fmt.Sprintf("FILTER: %s · esc clear", filter), pal.Bg, pal.Amber, true) + 2
	}
	viewHint := ""
	if hasTree {
		if mode == "tree" {
			viewHint = " · f table · space fold"
		} else {
			viewHint = " · f tree"
		}
	}
	if focused {
		explorerHint := " · m mode · O edit · E expand · K peek · W cols"
		c.Screen.DrawTruncated(hx, y, tblX+tblW-hx, hdr+viewHint+explorerHint, pal.Text, pal.Bg, vt.AttrBold)
	} else {
		c.Screen.DrawTruncated(hx, y, tblX+tblW-hx, hdr+"  (l / enter focus · / filter"+viewHint+")", pal.Text, pal.Bg, vt.AttrBold)
	}
	y++
	if sc.Description != "" {
		c.Screen.DrawTruncated(tblX, y, tblW, sc.Description, pal.Muted, pal.Bg, vt.AttrItalic)
	}

	cols := p.activeColumns(s, rows)
	activeCol := p.activeColIndex(cols)
	bodyX := tblX + 1 + render.StarGutterWidth
	bodyW := max(10, tblW-1-render.StarGutterWidth)
	widths := p.computeWidths(s, cols, rows, bodyW)
	startCol := settleColOffset(widths, bodyW, activeCol, p.colOffset)
	visCols, visWidths, hasLeft, hasRight := visibleColumns(widths, bodyW, startCol)

	// Line r.Y+3: column metadata & horizontal scroll strip (separate from column headers).
	metaY := r.Y + 3
	var focusedRec domain.Record
	hasFocusedRec := len(rows) > 0
	if hasFocusedRec {
		focusedRec = rows[p.rows.At(len(rows))]
	}
	p.drawColumnMetaStrip(c, tblX, bodyX, metaY, tblW, bodyW, sc, cols, activeCol, widths, visCols, hasLeft, hasRight, focusedRec, hasFocusedRec)

	// Line r.Y+4: table column header row.
	y = r.Y + 4
	p.drawTableHeader(c, tblX, bodyX, y, tblW, kind, cols, activeCol, visCols, visWidths, focused, scope)
	y++

	// Table rows.
	if len(rows) == 0 {
		emptyBG := pal.Bg
		if focused {
			emptyBG = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Text, emptyBG, 0)
			c.Screen.SetCell(tblX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: emptyBG, Width: 1})
		}
		emptyMsg := "No records yet — press n to create one."
		if filter != "" {
			emptyMsg = fmt.Sprintf("No %s records match %q — press esc to clear filter.", kind, filter)
		} else if scopedNoun {
			emptyMsg = fmt.Sprintf("No %s records in scope %q — press g w to switch scope or n to create.", kind, activeScope.Title)
		}
		c.Screen.DrawTruncated(tblX+2, y, tblW-3, emptyMsg, pal.Muted, emptyBG, vt.AttrItalic)
		return
	}

	peekExtra := p.peekExtraLines(r.H)
	avail := p.visibleRowCount(r.H)
	rowsBottom := r.Y + r.H - 1 - peekExtra
	cur, view, rendered := p.rows.At(len(rows)), p.rows, 0
	if h := c.Inset.Height(rows[cur].Ref(), tblW, max(1, avail-1)); h > 0 {
		view.Settle(len(rows), max(1, avail-h)) // a copy, so the page scrolls back afterwards
	}
	start := view.Top()
	for ri := start; ri < len(rows); ri++ {
		if y >= rowsBottom {
			break
		}
		rec := rows[ri]
		rendered++
		selectedRow := focused && ri == cur
		rowBG := pal.Bg
		if ri%2 == 1 {
			rowBG = pal.Surface
		}
		if selectedRow {
			if scope == scopeRow {
				rowBG = pal.FocusBg
			} else {
				rowBG = pal.SurfaceHi
			}
		} else if !focused && ri == cur {
			rowBG = pal.SurfaceHi
		}

		c.Screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Text, rowBG, 0)
		if selectedRow {
			c.Screen.SetCell(tblX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}
		starred := s.Starred(rec)
		c.Screen.DrawStarGutter(tblX+1, y, starred, rowBG, pal)
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: tblX, Y: y, W: tblW, H: 1},
			Scope: "page",
			Kind:  "row",
			ID:    rec.ID,
			Index: ri,
			Sub:   -1,
		})

		cx := bodyX
		for vi, ci := range visCols {
			col := cols[ci]
			dw := visWidths[vi]
			cellW := max(1, dw-1)
			val := cellTextSingleLine(s, rec, col)

			isFocusedCell := focused && ri == cur && ci == activeCol && (scope == scopeCell || scope == scopeColumn)
			isFocusedCol := focused && ci == activeCol && scope == scopeColumn

			cellBG := rowBG
			if isFocusedCell || isFocusedCol {
				cellBG = pal.FocusBg
				c.Screen.FillRect(render.Rect{X: cx, Y: y, W: cellW, H: 1}, ' ', pal.Text, cellBG, 0)
			}
			if isFocusedCell && cx > bodyX {
				c.Screen.SetCell(cx-1, y, vt.Cell{Rune: '▏', FG: pal.Focus, BG: rowBG, Width: 1})
			}

			fg, attr := cellStyle(col, ci, val, starred, pal)
			if isFocusedCell {
				attr |= vt.AttrBold | vt.AttrUnderline
				if val == "" {
					val = "—"
					fg = pal.Focus
				}
			}

			drawX, drawW := cx, cellW
			if ci == 0 && mode == "tree" && ri < len(tr) {
				node := tr[ri]
				if node.prefix != "" {
					px := c.Screen.DrawTruncated(drawX, y, drawW, node.prefix, pal.Muted, cellBG, 0)
					drawW -= px - drawX
					drawX = px
				}
				glyph, gCol := "· ", pal.Muted
				if node.hasChildren {
					if node.collapsed {
						glyph, gCol = "▸ ", pal.Amber
					} else {
						glyph, gCol = "▾ ", pal.Cyan
					}
				}
				if drawW > 2 {
					px := c.Screen.DrawText(drawX, y, 2, glyph, gCol, cellBG, vt.AttrBold)
					drawW -= px - drawX
					drawX = px
				}
				if node.collapsed && node.descendants > 0 {
					val = fmt.Sprintf("%s (+%d)", val, node.descendants)
				}
			}
			if drawW > 0 {
				c.Screen.DrawTruncated(drawX, y, drawW, val, fg, cellBG, attr)
			}
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: cx, Y: y, W: cellW, H: 1},
				Scope: "page",
				Kind:  "cell",
				ID:    col,
				Index: ri,
				Sub:   ci,
			})
			cx += dw
		}
		y++
		if ri == cur {
			y += c.Inset.Draw(rec.Ref(), render.Rect{X: tblX, Y: y, W: tblW, H: max(1, avail-1)})
		}
	}

	c.Screen.DrawScrollBadge(tblX+tblW, r.Y+1, start, rendered, len(rows), pal, pal.Bg)

	if len(cols) > 0 {
		col := cols[activeCol]
		if peekExtra > 0 {
			p.drawCellInspector(c, render.Rect{X: tblX, Y: rowsBottom, W: tblW, H: peekExtra + 1}, sc, focusedRec, col, activeCol, len(cols), scope, focused, s)
		} else {
			p.drawCellPeekBar(c, tblX, r.Y+r.H-1, tblW, sc, focusedRec, col, activeCol, len(cols), scope, focused, s)
		}
	}
}

func (p *Page) drawColumnMetaStrip(
	c page.Canvas,
	tblX, bodyX, y, tblW, bodyW int,
	sc domain.NounSchema,
	cols []string,
	activeCol int,
	widths []int,
	visCols []int,
	hasLeft, hasRight bool,
	rec domain.Record,
	hasRec bool,
) {
	if len(cols) == 0 {
		return
	}
	pal := c.Palette
	kind := sc.Kind
	col := cols[activeCol]
	typeLbl := propertyTypeLabel(sc, rec, col)

	leftX := bodyX
	rightLimit := tblX + tblW

	if hasRight && len(visCols) > 0 {
		hiddenR := len(cols) - 1 - visCols[len(visCols)-1]
		label := "▶"
		if hiddenR > 0 {
			label = fmt.Sprintf("+%d cols ▶", hiddenR)
		} else {
			label = "more ▶"
		}
		lw := runewidth.StringWidth(label)
		if rightLimit-lw > leftX+4 {
			c.Screen.DrawText(rightLimit-lw, y, lw, label, pal.Cyan, pal.Bg, vt.AttrBold)
			rightLimit -= lw + 2
		}
	}

	if hasLeft && len(visCols) > 0 {
		label := fmt.Sprintf("◀ +%d ", visCols[0])
		leftX = c.Screen.DrawText(leftX, y, max(0, rightLimit-leftX), label, pal.Cyan, pal.Bg, vt.AttrBold)
	}

	parts := []string{fmt.Sprintf("col %d/%d · %s [%s]", activeCol+1, len(cols), col, typeLbl)}
	if activeCol < len(widths) {
		parts = append(parts, fmt.Sprintf("w:%d", widths[activeCol]))
	}
	if p.isColExpanded(kind, col) {
		parts = append(parts, "WIDE")
	}
	if p.allCols[kind] {
		parts = append(parts, "ALL COLS")
	}
	if scCol := p.sortCol[kind]; scCol != "" && p.sortDir[kind] != 0 {
		arrow := "▲"
		if p.sortDir[kind] < 0 {
			arrow = "▼"
		}
		parts = append(parts, fmt.Sprintf("sort:%s %s", scCol, arrow))
	}
	if !hasRec {
		parts = append(parts, "empty")
	}
	meta := strings.Join(parts, " · ")
	if rightLimit > leftX {
		c.Screen.DrawTruncated(leftX, y, rightLimit-leftX, meta, pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawTableHeader(
	c page.Canvas,
	tblX, bodyX, y, tblW int,
	kind string,
	cols []string,
	activeCol int,
	visCols, visWidths []int,
	focused bool,
	scope string,
) {
	pal := c.Palette
	c.Screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	cx := bodyX
	for vi, ci := range visCols {
		col := cols[ci]
		dw := visWidths[vi]
		cellW := max(1, dw-1)

		label := strings.ToUpper(col)
		if p.sortCol[kind] == col && p.sortDir[kind] != 0 {
			if p.sortDir[kind] > 0 {
				label += " ▲"
			} else {
				label += " ▼"
			}
		}

		fg := pal.Blue
		bg := pal.Surface
		attr := vt.AttrBold
		if p.isColExpanded(kind, col) {
			fg = pal.Amber
		} else if p.sortCol[kind] == col && p.sortDir[kind] != 0 {
			fg = pal.Emerald
		}

		if focused && ci == activeCol {
			switch scope {
			case scopeColumn:
				fg = pal.Bg
				bg = pal.Focus
				c.Screen.FillRect(render.Rect{X: cx, Y: y, W: cellW, H: 1}, ' ', fg, bg, attr)
			case scopeCell:
				fg = pal.Focus
				bg = pal.FocusBg
				attr |= vt.AttrUnderline
				c.Screen.FillRect(render.Rect{X: cx, Y: y, W: cellW, H: 1}, ' ', fg, bg, attr)
			}
		}

		c.Screen.DrawTruncated(cx, y, cellW, label, fg, bg, attr)
		cx += dw
	}
}

func (p *Page) drawCellPeekBar(
	c page.Canvas,
	x, y, w int,
	sc domain.NounSchema,
	rec domain.Record,
	col string,
	activeCol, totalCols int,
	scope string,
	focused bool,
	s page.Snapshot,
) {
	pal := c.Palette
	bg := pal.Surface
	if focused {
		bg = pal.SurfaceHi
	}
	c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)

	cx := x + 1
	endX := x + w - 1
	scopeTag := strings.ToUpper(scope)
	if scope == scopeColumn {
		scopeTag = "COL"
	}
	cx = c.Screen.DrawText(cx, y, max(0, endX-cx), scopeTag, pal.Cyan, bg, vt.AttrBold)
	cx = c.Screen.DrawText(cx, y, max(0, endX-cx), fmt.Sprintf(" %d/%d ", activeCol+1, totalCols), pal.Muted, bg, 0)

	typeLbl := propertyTypeLabel(sc, rec, col)
	cx = c.Screen.DrawText(cx, y, max(0, endX-cx), col, pal.Blue, bg, vt.AttrBold)
	cx = c.Screen.DrawText(cx, y, max(0, endX-cx), " ["+typeLbl+"]", pal.Muted, bg, 0)
	if p.isColExpanded(sc.Kind, col) {
		cx = c.Screen.DrawText(cx, y, max(0, endX-cx), " WIDE", pal.Amber, bg, vt.AttrBold)
	}
	cx = c.Screen.DrawText(cx, y, max(0, endX-cx), " │ ", pal.Border, bg, 0)

	val := formatPeekValue(s, rec, col)
	if endX > cx {
		fg := pal.Text
		if val == "(empty)" {
			fg = pal.Muted
		}
		c.Screen.DrawTruncated(cx, y, endX-cx, val, fg, bg, 0)
	}
}

func (p *Page) drawCellInspector(
	c page.Canvas,
	r render.Rect,
	sc domain.NounSchema,
	rec domain.Record,
	col string,
	activeCol, totalCols int,
	scope string,
	focused bool,
	s page.Snapshot,
) {
	pal := c.Palette
	bg := pal.Surface
	if focused {
		bg = pal.SurfaceHi
	}
	c.Screen.FillRect(r, ' ', pal.Text, bg, 0)
	c.Screen.DrawHLine(r.X, r.Y, r.W, pal.Cyan, bg)

	typeLbl := propertyTypeLabel(sc, rec, col)
	head := fmt.Sprintf(" INSPECT %s:%s · %s [%s] (%d/%d · %s) ", rec.Kind, rec.ID, col, typeLbl, activeCol+1, totalCols, scope)
	hint := " O edit · E expand · K close "
	hintW := runewidth.StringWidth(hint)
	headMax := max(0, r.W-hintW-2)
	c.Screen.DrawTruncated(r.X+1, r.Y, headMax, head, pal.Cyan, bg, vt.AttrBold)
	if r.W > hintW+4 {
		c.Screen.DrawText(r.X+r.W-hintW-1, r.Y, hintW, hint, pal.Muted, bg, 0)
	}

	rawVal := s.Text(rec, col)
	if raw := cellRawText(rec, col); raw != "" && raw != rawVal {
		rawVal = fmt.Sprintf("%s\nraw: %s", rawVal, raw)
	}
	if ps, ok := propertySpecFor(sc, rec, col); ok && len(ps.Options) > 0 {
		rawVal = fmt.Sprintf("%s\noptions: %s", rawVal, strings.Join(ps.Options, ", "))
	}

	bodyLines := max(1, r.H-1)
	wrapped := wrapCellLines(rawVal, max(1, r.W-4), bodyLines)
	for i, line := range wrapped {
		fg := pal.Text
		var attr vt.Attr
		if line == "(empty)" || strings.HasPrefix(line, "raw: ") || strings.HasPrefix(line, "options: ") {
			fg = pal.Muted
			attr = vt.AttrItalic
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+1+i, max(1, r.W-4), line, fg, bg, attr)
	}
}

func formatPeekValue(s page.Snapshot, rec domain.Record, col string) string {
	val := cellTextSingleLine(s, rec, col)
	raw := strings.ReplaceAll(cellRawText(rec, col), "\n", " ↵ ")
	if val == "" {
		if raw != "" {
			return raw
		}
		return "(empty)"
	}
	if raw != "" && raw != val {
		return fmt.Sprintf("%s (%s)", val, raw)
	}
	return val
}

func cellStyle(col string, ci int, val string, starred bool, pal render.Palette) (vt.Color, vt.Attr) {
	fg := pal.Text
	var attr vt.Attr
	switch col {
	case "id":
		fg = pal.Muted
	case "key":
		fg = pal.Amber
	case "mode":
		if strings.HasPrefix(val, "minor.") {
			fg = pal.Emerald
		} else {
			fg = pal.Cyan
		}
	case "enabled", "starred", "pinned", "unread", "archived":
		if val == "true" {
			fg = pal.Emerald
		} else {
			fg = pal.Rose
		}
	case "status", "laneStatus", "checks", "runStatus", "priority":
		fg = pal.SemanticColor(val)
	default:
		if ci == 0 {
			fg, attr = render.StarredText(starred, fg, attr, pal)
		}
	}
	return fg, attr
}

func scopeChipColor(sc domain.ScopeSpec, pal render.Palette) vt.Color {
	col := pal.SemanticColor(sc.Color)
	if sc.Color == "" || col == pal.TextDim || col == pal.Focus || col == pal.FocusBg {
		col = pal.Violet
	}
	if col == pal.Focus || col == pal.FocusBg {
		col = pal.Cyan
	}
	return col
}

func drawScopeBadge(scr *render.Screen, x, y, maxX int, sc domain.ScopeSpec, pal render.Palette) int {
	icon := sc.Icon
	if icon == "" {
		icon = domain.DefaultScopeIcon
	}
	title := render.Truncate(sc.Title, 20)
	if title == "" {
		title = sc.ID
	}
	return scr.DrawBadge(x, y, maxX, icon+" "+title, pal.Bg, scopeChipColor(sc, pal), true)
}
