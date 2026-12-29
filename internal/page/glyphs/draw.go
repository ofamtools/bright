package glyphs

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"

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

	title := fmt.Sprintf("◈ %s  (%d / %d)", p.title, len(items), len(p.all))
	sc.DrawTruncated(x, y, max(4, iw-14), title, pal.Accent, pal.Surface, vt.AttrBold)
	y++

	if p.custom {
		p.drawCustomBar(sc, x, y, iw, pal)
	} else {
		picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", p.editing, p.buf, p.filterMode(s), len(items), len(p.all), s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(s, p.editing), pal)
	}
	y++

	// Category tab strip.
	tx := x
	for i, cat := range Categories {
		fg, bg, bold := pal.Muted, pal.SurfaceHi, false
		if i == p.catIdx {
			fg, bg, bold = pal.Bg, pal.Cyan, true
		}
		next := sc.DrawBadge(tx, y, x+iw, cat, fg, bg, bold)
		if next == tx {
			break
		}
		tx = next + 1
	}
	y += 2

	previewH := 0
	if footerY-y >= 7 {
		previewH = 4
	}
	gridRows := max(1, footerY-y-previewH)
	cols := max(1, p.cols)
	cellW := max(10, iw/cols)

	totalRows := max(1, (len(items)+cols-1)/cols)
	if len(items) == 0 {
		totalRows = 0
		sc.DrawTruncated(x+1, y, iw-2, "No matching glyphs. Press c to type a custom symbol or tab to switch category.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		for r := 0; r < gridRows; r++ {
			rowIdx := p.topRow + r
			if rowIdx >= totalRows {
				break
			}
			for col := 0; col < cols; col++ {
				idx := col*totalRows + rowIdx
				if idx >= len(items) {
					break
				}
				p.drawCell(sc, x+col*cellW, y+r, cellW-1, items[idx], idx == p.cursor, pal)
			}
		}
	}

	sc.DrawScrollBadge(x+iw, box.Y+1, p.topRow, min(gridRows, max(0, totalRows-p.topRow)), totalRows, pal, pal.Surface)

	if previewH > 0 {
		p.drawPreview(sc, x, footerY-previewH, iw, items, pal)
	}

	foot := "h/j/k/l move · tab category · / filter · c custom · enter pick · esc cancel"
	if p.custom {
		foot = "CUSTOM GLYPH · type or paste symbol · enter apply · esc back to table"
	} else if p.editing {
		foot = "FILTER · type name or keyword (star, git, arrow…) · enter/esc normal, then enter pick"
	}
	sc.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}

func (p *Page) drawCustomBar(sc *render.Screen, x, y, iw int, pal render.Palette) {
	sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
	tx := sc.DrawBadge(x, y, x+iw, "CUSTOM", pal.Bg, pal.Amber, true) + 1
	vis, cur := render.WindowLine(p.customBuf.String(), p.customBuf.Cursor(), max(6, iw-(tx-x)-4))
	sc.DrawTruncated(tx, y, max(4, iw-(tx-x)-2), "> "+vis, pal.Amber, pal.Bg, vt.AttrBold)
	sc.SetCursor(tx+2+cur, y, true)
}

func (p *Page) drawCell(sc *render.Screen, x, y, w int, g Glyph, focused bool, pal render.Palette) {
	bg := pal.Surface
	if focused {
		bg = pal.FocusBg
		sc.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
		sc.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	symFG := pal.Cyan
	if focused {
		symFG = pal.Accent
	}
	sc.DrawTruncated(x+2, y, 2, g.Symbol, symFG, bg, vt.AttrBold)
	mark := ""
	if g.Symbol == p.current {
		mark = " ●"
	}
	attr := vt.Attr(0)
	if focused {
		attr = vt.AttrBold
	}
	sc.DrawTruncated(x+5, y, max(3, w-5), g.Name+mark, pal.Text, bg, attr)
}

func (p *Page) drawPreview(sc *render.Screen, x, y, iw int, items []Glyph, pal render.Palette) {
	sc.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	if len(items) == 0 && !p.custom {
		return
	}
	var g Glyph
	if p.custom {
		sym := strings.TrimSpace(p.customBuf.String())
		g = Glyph{Symbol: sym, Name: "custom", Category: "Custom"}
	} else {
		g = items[max(0, min(p.cursor, len(items)-1))]
	}
	if g.Symbol == "" {
		sc.DrawTruncated(x, y+1, iw, "Type or paste any Unicode icon or emoji", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	r, _ := utf8.DecodeRuneInString(g.Symbol)
	cw := max(1, runewidth.StringWidth(g.Symbol))
	cx := sc.DrawBadge(x, y+1, x+iw, " "+g.Symbol+" ", pal.Bg, pal.Accent, true) + 2
	meta := fmt.Sprintf("%s  ·  %s  ·  U+%04X  ·  %d-cell", g.Name, g.Category, r, cw)
	sc.DrawTruncated(cx, y+1, max(4, x+iw-cx), meta, pal.Text, pal.Surface, vt.AttrBold)

	sample := fmt.Sprintf("%s Sample Noun   ·   %s Project Title", g.Symbol, g.Symbol)
	sx := sc.DrawTruncated(x, y+2, max(4, iw-18), sample, pal.Cyan, pal.Surface, vt.AttrBold) + 2
	if g.Keywords != "" {
		sc.DrawTruncated(sx, y+2, max(0, x+iw-sx), g.Keywords, pal.Muted, pal.Surface, 0)
	}
}
