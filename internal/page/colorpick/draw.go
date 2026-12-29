package colorpick

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, max(8, box.W-4), box.Y+1
	footerY := box.Y + box.H - 2

	items := p.filtered(s)
	p = p.laidOut(box.W, box.H, len(items))

	modeLbl := "SEMANTIC"
	if p.hexMode {
		modeLbl = "HEX #RRGGBB"
	}
	title := fmt.Sprintf("Color Picker · %s  (%d / %d)", p.title, len(items), len(p.swatches))
	tx := sc.DrawTruncated(x, y, max(4, iw-len(modeLbl)-14), title, pal.Accent, pal.Surface, vt.AttrBold) + 2
	sc.DrawBadge(tx, y, x+iw-10, modeLbl, pal.Bg, pal.Cyan, true)
	y++

	if p.hexInput {
		p.drawHexBar(sc, x, y, iw, pal)
	} else {
		picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", p.editing, p.buf, p.filterMode(s), len(items), len(p.swatches), s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(s, p.editing), pal)
	}
	y += 2

	previewH := 0
	if footerY-y >= 7 {
		previewH = 4
	}
	gridRows := max(1, footerY-y-previewH)
	cols := max(1, p.cols)
	cellW := max(10, iw/cols)

	if len(items) == 0 {
		msg := "No matching colors. Press / to change the filter."
		if p.hexMode {
			msg = "No matching colors. Press / to change the filter or # for custom #RRGGBB."
		}
		sc.DrawTruncated(x+1, y, iw-2, msg, pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		for r := 0; r < gridRows; r++ {
			rowIdx := p.topRow + r
			if rowIdx*cols >= len(items) {
				break
			}
			for col := 0; col < cols; col++ {
				idx := rowIdx*cols + col
				if idx >= len(items) {
					break
				}
				p.drawCell(sc, x+col*cellW, y+r, cellW-1, items[idx], idx == p.cursor, pal)
			}
		}
	}

	totalRows := (len(items) + cols - 1) / cols
	sc.DrawScrollBadge(x+iw, box.Y+1, p.topRow, min(gridRows, max(0, totalRows-p.topRow)), totalRows, pal, pal.Surface)

	if previewH > 0 {
		p.drawPreview(sc, x, footerY-previewH, iw, items, pal)
	}

	foot, footFG := "h/j/k/l move · / filter · enter pick · esc cancel", pal.Muted
	if p.hexMode {
		foot = "h/j/k/l move · / filter · # custom hex · enter pick · esc cancel"
	}
	if p.hexInput {
		foot = "HEX INPUT · type #RRGGBB · enter apply · esc back to swatches"
		if p.hexErr != "" {
			foot, footFG = p.hexErr, pal.Rose
		}
	} else if p.editing {
		foot = "FILTER · type name or hex · enter/esc normal, then enter pick"
	}
	sc.DrawTruncated(x, footerY, iw, foot, footFG, pal.Surface, 0)
}

func (p *Page) drawHexBar(sc *render.Screen, x, y, iw int, pal render.Palette) {
	sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
	tx := sc.DrawBadge(x, y, x+iw, "HEX #", pal.Bg, pal.Amber, true) + 1
	raw := p.hexBuf.String()
	vis, cur := render.WindowLine(raw, p.hexBuf.Cursor(), max(8, iw-(tx-x)-14))
	sc.DrawTruncated(tx, y, max(4, iw-(tx-x)-12), "> "+vis, pal.Amber, pal.Bg, vt.AttrBold)
	sc.SetCursor(tx+2+cur, y, true)
	if norm, ok := NormalizeHex(raw); ok && iw >= 24 {
		col := render.Hex(norm)
		px := x + iw - 12
		for i := 0; i < 4; i++ {
			sc.SetCell(px+i, y, vt.Cell{Rune: '█', FG: col, BG: pal.Bg, Width: 1})
		}
		sc.DrawTruncated(px+5, y, 7, norm, pal.Text, pal.Bg, vt.AttrBold)
	}
}

func (p *Page) drawCell(sc *render.Screen, x, y, w int, sw Swatch, focused bool, pal render.Palette) {
	bg := pal.Surface
	if focused {
		bg = pal.FocusBg
		sc.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
		sc.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	col := swatchColor(sw, p.hexMode, pal)
	sc.SetCell(x+2, y, vt.Cell{Rune: '█', FG: col, BG: bg, Width: 1})
	sc.SetCell(x+3, y, vt.Cell{Rune: '█', FG: col, BG: bg, Width: 1})

	isCurrent := (p.hexMode && strings.EqualFold(sw.Hex, p.current)) || strings.EqualFold(sw.Name, p.current)
	mark := ""
	if isCurrent {
		mark = " ●"
	}
	nameW := max(4, w-5)
	if p.hexMode && w >= 20 {
		sc.DrawTruncated(x+5, y, w-13, sw.Name+mark, pal.Text, bg, boldIf(focused))
		sc.DrawTruncated(x+w-7, y, 7, sw.Hex, pal.Muted, bg, 0)
		return
	}
	sc.DrawTruncated(x+5, y, nameW, sw.Name+mark, pal.Text, bg, boldIf(focused))
}

func (p *Page) drawPreview(sc *render.Screen, x, y, iw int, items []Swatch, pal render.Palette) {
	sc.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	if len(items) == 0 && !p.hexInput {
		return
	}
	var sw Swatch
	if p.hexInput {
		if norm, ok := NormalizeHex(p.hexBuf.String()); ok {
			sw = Swatch{Name: "custom", Hex: norm, Group: "Custom"}
		} else {
			sc.DrawTruncated(x, y+1, iw, "Type a 3- or 6-digit hex color such as #38BDF8 or #F59E0B", pal.Muted, pal.Surface, vt.AttrItalic)
			return
		}
	} else {
		sw = items[max(0, min(p.cursor, len(items)-1))]
	}
	col := swatchColor(sw, p.hexMode, pal)
	for dy := 1; dy <= 2; dy++ {
		for dx := 0; dx < 6; dx++ {
			sc.SetCell(x+dx, y+dy, vt.Cell{Rune: '█', FG: col, BG: pal.Surface, Width: 1})
		}
	}
	infoX := x + 8
	value := sw.Name
	if p.hexMode {
		value = sw.Hex
	}
	sc.DrawTruncated(infoX, y+1, max(4, iw-8), fmt.Sprintf("%s  ·  %s  (%s)", sw.Name, sw.Hex, sw.Group), pal.Text, pal.Surface, vt.AttrBold)
	cx := sc.DrawBadge(infoX, y+2, x+iw, value, contrastFG(col, pal), col, true) + 2
	cx = sc.DrawTruncated(cx, y+2, max(0, x+iw-cx), "◈ Sample Title", col, pal.Surface, vt.AttrBold) + 2
	if p.current != "" && !strings.EqualFold(p.current, value) {
		sc.DrawTruncated(cx, y+2, max(0, x+iw-cx), "was "+p.current, pal.Muted, pal.Surface, 0)
	}
}

func boldIf(on bool) vt.Attr {
	if on {
		return vt.AttrBold
	}
	return 0
}
