package themepick

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type tokenRow struct {
	label string
	prop  string
	hex   string
	col   vt.Color
	dflt  bool
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, max(8, box.W-4), box.Y+1
	footerY := box.Y + box.H - 2

	items := p.filtered(s)
	p = p.laidOut(box.W, box.H, len(items))
	title := fmt.Sprintf("◐ %s  (%d / %d)", p.title, len(items), len(p.entries))
	sc.DrawTruncated(x, y, max(4, iw-12), title, pal.Accent, pal.Surface, vt.AttrBold)
	y++

	picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", p.insert, p.buf, p.filterMode(s), len(items), len(p.entries), s == nil || s.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(s, p.insert), pal)
	y += 2

	bodyH := max(1, footerY-y)
	listH := listHeight(box.W, bodyH, len(items))
	if iw >= twoPaneWidth {
		leftW := max(22, min(34, iw*38/100))
		rightX := x + leftW + 3
		rightW := max(12, iw-leftW-3)
		p.drawList(sc, render.Rect{X: x, Y: y, W: leftW, H: bodyH}, items, pal)
		sc.DrawVLine(x+leftW+1, y, bodyH, pal.Border, pal.Surface)
		p.drawPreviewPane(sc, render.Rect{X: rightX, Y: y, W: rightW, H: bodyH}, items, pal)
	} else {
		p.drawList(sc, render.Rect{X: x, Y: y, W: iw, H: listH}, items, pal)
		if bodyH-listH >= 4 {
			sc.DrawHLine(x, y+listH, iw, pal.Border, pal.Surface)
			p.drawPreviewPane(sc, render.Rect{X: x, Y: y + listH + 1, W: iw, H: bodyH - listH - 1}, items, pal)
		}
	}

	foot := "j/k preview theme · / filter · enter apply · esc cancel"
	if p.insert {
		foot = "FILTER · type theme name · enter/esc normal, then enter apply"
	}
	sc.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}

func (p *Page) drawList(sc *render.Screen, area render.Rect, items []entry, pal render.Palette) {
	sc.DrawTruncated(area.X, area.Y, area.W, "THEMES", pal.Cyan, pal.Surface, vt.AttrBold)
	maxRows := max(1, area.H-1)
	cur := p.rows.At(len(items))
	start := p.rows.Top()

	if len(items) == 0 {
		sc.DrawTruncated(area.X+1, area.Y+1, max(1, area.W-1), "No matching themes.", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	for i := start; i < len(items) && i < start+maxRows; i++ {
		e := items[i]
		ry := area.Y + 1 + (i - start)
		bg := pal.Surface
		if i == cur {
			bg = pal.FocusBg
			sc.FillRect(render.Rect{X: area.X, Y: ry, W: area.W, H: 1}, ' ', pal.Text, bg, 0)
			sc.SetCell(area.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		dotsW := 0
		if !e.empty && area.W >= 18 {
			dotsW = 5
			prev := render.PaletteFromRecord(e.rec)
			dx := area.X + area.W - 4
			for j, col := range []vt.Color{prev.Bg, prev.Surface, prev.Accent, prev.Text} {
				sc.SetCell(dx+j, ry, vt.Cell{Rune: '█', FG: col, BG: bg, Width: 1})
			}
		}
		mark := ""
		if e.id == p.current && !e.empty {
			mark = " ★"
		}
		fg := pal.Text
		if e.empty {
			fg = pal.Muted
		}
		attr := vt.Attr(0)
		if i == cur {
			attr = vt.AttrBold
		}
		sc.DrawTruncated(area.X+2, ry, max(4, area.W-2-dotsW), e.title+mark, fg, bg, attr)
	}
}

func (p *Page) drawPreviewPane(sc *render.Screen, area render.Rect, items []entry, pal render.Palette) {
	if len(items) == 0 || area.H < 2 || area.W < 10 {
		return
	}
	e := items[p.rows.At(len(items))]
	if e.empty {
		sc.DrawTruncated(area.X, area.Y, area.W, "No Theme Override", pal.Text, pal.Surface, vt.AttrBold)
		sc.DrawTruncated(area.X, area.Y+2, area.W, "Clears this theme reference so it inherits the active global theme.", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}

	prev := render.PaletteFromRecord(e.rec)
	y := area.Y
	cx := sc.DrawTruncated(area.X, y, max(4, area.W-12), e.title, pal.Text, pal.Surface, vt.AttrBold)
	if e.id == p.current {
		sc.DrawBadge(cx+2, y, area.X+area.W, "ACTIVE", pal.Bg, pal.Emerald, true)
	}
	y += 2

	tokens := themeTokens(e.rec, prev)
	cols := 1
	if area.W >= 46 {
		cols = 2
	}
	tokenRows := (len(tokens) + cols - 1) / cols
	maxTokenRows := max(1, min(tokenRows, area.H-2))
	if area.H >= 13 {
		maxTokenRows = min(tokenRows, max(5, area.H-8))
	}
	colW := area.W / cols
	for i := 0; i < len(tokens); i++ {
		r := i % max(1, maxTokenRows)
		col := i / max(1, maxTokenRows)
		if col >= cols || y+r >= area.Y+area.H {
			continue
		}
		tx := area.X + col*colW
		tw := colW - 1
		tok := tokens[i]
		sc.SetCell(tx, y+r, vt.Cell{Rune: '█', FG: tok.col, BG: pal.Surface, Width: 1})
		sc.SetCell(tx+1, y+r, vt.Cell{Rune: '█', FG: tok.col, BG: pal.Surface, Width: 1})
		label := fmt.Sprintf(" %-9s %s", tok.label, tok.hex)
		if tok.dflt && tw >= 22 {
			label += " ·"
		}
		sc.DrawTruncated(tx+2, y+r, max(2, tw-2), label, pal.TextDim, pal.Surface, 0)
	}

	cardY := y + maxTokenRows + 1
	cardH := area.Y + area.H - cardY
	if cardH >= 5 && area.W >= 18 {
		drawLiveCard(sc, render.Rect{X: area.X, Y: cardY, W: area.W, H: min(cardH, 9)}, e.title, prev)
	}
}

func drawLiveCard(sc *render.Screen, r render.Rect, name string, prev render.Palette) {
	sc.DrawBox(r, prev.Border, prev.Bg, true)
	ix, iw := r.X+2, max(4, r.W-4)
	y := r.Y + 1
	if y >= r.Y+r.H-1 {
		return
	}
	// Miniature header bar rendered in the previewed theme's exact surface & accent.
	sc.FillRect(render.Rect{X: r.X + 1, Y: y, W: max(0, r.W-2), H: 1}, ' ', prev.Text, prev.Surface, 0)
	hx := sc.DrawTruncated(ix, y, max(4, iw-14), "◈ "+name, prev.Accent, prev.Surface, vt.AttrBold) + 2
	hx = sc.DrawTruncated(hx, y, max(0, r.X+r.W-2-hx), "Tasks", prev.Text, prev.Surface, vt.AttrBold) + 2
	sc.DrawTruncated(hx, y, max(0, r.X+r.W-2-hx), "Agents", prev.Muted, prev.Surface, 0)
	y++

	// Normal row on Bg.
	if y < r.Y+r.H-1 {
		sc.DrawTruncated(ix, y, iw, "  ◆ Build visual color & glyph pickers", prev.Text, prev.Bg, 0)
		y++
	}
	// Focused row using the previewed theme's own FocusBg and Focus rail.
	if y < r.Y+r.H-1 {
		sc.FillRect(render.Rect{X: r.X + 1, Y: y, W: max(0, r.W-2), H: 1}, ' ', prev.Text, prev.FocusBg, 0)
		sc.SetCell(r.X+1, y, vt.Cell{Rune: '▌', FG: prev.Focus, BG: prev.FocusBg, Width: 1})
		sc.DrawTruncated(ix, y, iw, "★ Preview active theme live", prev.Text, prev.FocusBg, vt.AttrBold)
		y++
	}
	// Surface card strip with Accent / Incoming / NoProject tokens.
	if y < r.Y+r.H-1 {
		sc.FillRect(render.Rect{X: r.X + 1, Y: y, W: max(0, r.W-2), H: 1}, ' ', prev.Muted, prev.Surface, 0)
		sx := sc.DrawTruncated(ix, y, max(4, iw/2), "● accent", prev.Accent, prev.Surface, vt.AttrBold) + 2
		sx = sc.DrawTruncated(sx, y, max(0, r.X+r.W-2-sx), "● incoming", prev.Incoming, prev.Surface, 0) + 2
		sc.DrawTruncated(sx, y, max(0, r.X+r.W-2-sx), "● unassigned", prev.NoProject, prev.Surface, 0)
		y++
	}
	// Muted metadata footer line.
	if y < r.Y+r.H-1 {
		sc.DrawTruncated(ix, y, iw, "3 records · muted copy · preview only", prev.Muted, prev.Bg, vt.AttrItalic)
	}
}

func themeTokens(rec domain.Record, prev render.Palette) []tokenRow {
	defs := []struct {
		label, prop string
		col         vt.Color
	}{
		{"Bg", "bg", prev.Bg},
		{"Surface", "surface", prev.Surface},
		{"Accent", "accent", prev.Accent},
		{"Focus", "focus", prev.Focus},
		{"FocusBg", "focusBg", prev.FocusBg},
		{"Text", "text", prev.Text},
		{"Muted", "muted", prev.Muted},
		{"Incoming", "incoming", prev.Incoming},
		{"NoProject", "noProject", prev.NoProject},
	}
	out := make([]tokenRow, len(defs))
	for i, d := range defs {
		raw := strings.TrimSpace(rec.StringProp(d.prop))
		dflt := raw == ""
		hex := cmp.Or(strings.ToUpper(raw), formatHex(d.col))
		out[i] = tokenRow{label: d.label, prop: d.prop, hex: hex, col: d.col, dflt: dflt}
	}
	return out
}

func formatHex(c vt.Color) string {
	if !c.IsRGB() {
		return "—"
	}
	r, g, b := c.Components()
	return fmt.Sprintf("#%02X%02X%02X", r, g, b)
}
