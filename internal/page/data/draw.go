package data

import (
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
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

	kinds := kinds(s)
	cur := p.nouns.At(len(kinds))
	for i := p.nouns.Top(); i < len(kinds); i++ {
		if sy >= r.Y+r.H-1 {
			break
		}
		k := kinds[i]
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
		sy++
	}

}

func (p *Page) drawTable(c page.Canvas, r render.Rect, sc domain.NounSchema, s page.Snapshot) {
	pal, tblX, tblW := c.Palette, r.X, r.W
	focused := c.Live && !p.nounsFocus
	y := r.Y + 1

	kind := p.kind(s)
	rows, tr, mode, hasTree := p.displayRows(s)
	filter := strings.TrimSpace(p.search.Text())
	hdr := fmt.Sprintf("%s %s (%d records)", sc.Icon, kind, len(rows))
	if filter != "" {
		hdr = fmt.Sprintf("%s %s (%d/%d matching)", sc.Icon, kind, len(rows), s.Count(kind))
	}
	hx := tblX
	viewLabel := "TABLE"
	if mode == "tree" {
		viewLabel = "TREE"
	}
	if focused {
		hx = c.Screen.DrawBadge(tblX, y, tblX+tblW, viewLabel+" · FOCUSED", pal.Bg, pal.Focus, true) + 2
	} else if hasTree {
		hx = c.Screen.DrawBadge(tblX, y, tblX+tblW, viewLabel, pal.Bg, pal.Cyan, true) + 2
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
		c.Screen.DrawTruncated(hx, y, tblX+tblW-hx, hdr+viewHint, pal.Text, pal.Bg, vt.AttrBold)
	} else {
		c.Screen.DrawTruncated(hx, y, tblX+tblW-hx, hdr+"  (l / enter focus · / filter"+viewHint+")", pal.Text, pal.Bg, vt.AttrBold)
	}
	y++
	if sc.Description != "" {
		c.Screen.DrawTruncated(tblX, y, tblW, sc.Description, pal.Muted, pal.Bg, vt.AttrItalic)
	}
	y += 2

	label := sc.EffectiveLabelProp()
	cols := []string{label}
	for _, col := range sc.Columns {
		if col != label && col != "id" {
			cols = append(cols, col)
		}
	}
	cols = append(cols, "id")
	bodyX := tblX + 1 + render.StarGutterWidth
	bodyW := max(10, tblW-1-render.StarGutterWidth)
	colW := bodyW / len(cols)
	if colW < 10 {
		colW = 10
	}

	// Table header row
	c.Screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	for ci, col := range cols {
		c.Screen.DrawTruncated(bodyX+ci*colW, y, colW-1, strings.ToUpper(col), pal.Blue, pal.Surface, vt.AttrBold)
	}
	y++

	// Table rows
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
		}
		c.Screen.DrawTruncated(tblX+2, y, tblW-3, emptyMsg, pal.Muted, emptyBG, vt.AttrItalic)
		return
	}
	avail := r.H - rowsTop - 1
	cur, view, rendered := p.rows.At(len(rows)), p.rows, 0
	if h := c.Inset.Height(rows[cur].Ref(), tblW, avail-1); h > 0 {
		view.Settle(len(rows), avail-h) // a copy, so the page scrolls back afterwards
	}
	start := view.Top()
	for ri := start; ri < len(rows); ri++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := rows[ri]
		rendered++
		selected := focused && ri == cur
		bg := pal.Bg
		if ri%2 == 1 {
			bg = pal.Surface
		}
		if selected {
			bg = pal.FocusBg
		}
		c.Screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Text, bg, 0)
		if selected {
			c.Screen.SetCell(tblX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := s.Starred(rec)
		c.Screen.DrawStarGutter(tblX+1, y, starred, bg, pal)
		for ci, col := range cols {
			val := s.Text(rec, col)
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
			case "enabled":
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
			cellX := bodyX + ci*colW
			cellW := colW - 1
			if ci == 0 && mode == "tree" && ri < len(tr) {
				node := tr[ri]
				if node.prefix != "" {
					px := c.Screen.DrawTruncated(cellX, y, cellW, node.prefix, pal.Muted, bg, 0)
					cellW -= px - cellX
					cellX = px
				}
				glyph, gCol := "· ", pal.Muted
				if node.hasChildren {
					if node.collapsed {
						glyph, gCol = "▸ ", pal.Amber
					} else {
						glyph, gCol = "▾ ", pal.Cyan
					}
				}
				if cellW > 2 {
					px := c.Screen.DrawText(cellX, y, 2, glyph, gCol, bg, vt.AttrBold)
					cellW -= px - cellX
					cellX = px
				}
				if node.collapsed && node.descendants > 0 {
					val = fmt.Sprintf("%s (+%d)", val, node.descendants)
				}
			}
			if cellW > 0 {
				c.Screen.DrawTruncated(cellX, y, cellW, val, fg, bg, attr)
			}
		}
		y++
		if ri == cur {
			y += c.Inset.Draw(rec.Ref(), render.Rect{X: tblX, Y: y, W: tblW, H: avail - 1})
		}
	}
	c.Screen.DrawScrollBadge(tblX+tblW, r.Y+1, start, rendered, len(rows), pal, pal.Bg)
}
