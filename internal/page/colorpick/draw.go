package colorpick

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRecord []byte

type sight struct {
	view                *Page
	items               []Swatch
	gridRows, totalRows int
}

func (s *sight) set(v *Page, items []Swatch, cols, h int) {
	bodyH, previewH := max(1, h-6), 0
	if bodyH >= 7 {
		previewH = 4
	}
	cols = max(1, cols)
	s.view, s.items, s.gridRows, s.totalRows = v, items, max(1, bodyH-previewH), (len(items)+cols-1)/cols
}

func (s *sight) state() (*Page, []Swatch, int, int) { return s.view, s.items, s.gridRows, s.totalRows }

func (p *Page) initHost() *Page {
	p.see = &sight{}
	p.host = declarative.New(declarative.Spec{
		View: viewRecord, Arrange: presenter.NewList, Scope: "modal", Read: p.read,
		Do:       func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{"scrollBadge": p.drawScrollBadge, "bar": p.drawBar, "grid": p.drawGrid, "preview": p.drawPreview},
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	items := p.filtered(s)
	v := p.laidOut(c.Area.W, c.Area.H, len(items))
	p.see.set(v, items, v.cols, c.Area.H)
	p.host.Draw(c, s)
}

func (p *Page) read(page.Snapshot) declarative.Reading {
	v, items, _, _ := p.see.state()
	if v == nil {
		return declarative.Reading{}
	}
	iw, showPreview, previewH := max(8, v.lastW-4), v.lastH-6 >= 7, 0
	if showPreview {
		previewH = 4
	}
	modeLbl := "SEMANTIC"
	if v.hexMode {
		modeLbl = "HEX #RRGGBB"
	}
	title := runewidth.Truncate(fmt.Sprintf("Color Picker · %s  (%d / %d)", v.title, len(items), len(v.swatches)), max(4, iw-len(modeLbl)-14), "…")
	emptyMsg := "No matching colors. Press / to change the filter."
	if v.hexMode {
		emptyMsg = "No matching colors. Press / to change the filter or # for custom #RRGGBB."
	}
	foot, hasHexErr := "h/j/k/l move · / filter · enter pick · esc cancel", false
	if v.hexMode {
		foot = "h/j/k/l move · / filter · # custom hex · enter pick · esc cancel"
	}
	if v.hexInput {
		foot = "HEX INPUT · type #RRGGBB · enter apply · esc back to swatches"
		if v.hexErr != "" {
			foot, hasHexErr = v.hexErr, true
		}
	} else if v.editing {
		foot = "FILTER · type name or hex · enter/esc normal, then enter pick"
	}
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			declarative.Text("title", title), declarative.Text("modeBadge", " "+modeLbl+" "),
			declarative.Flag("empty", len(items) == 0), declarative.Text("emptyMsg", emptyMsg),
			declarative.Flag("showPreview", showPreview), {Name: "previewH", Value: value.IntOf(previewH)},
			declarative.Text("foot", foot), declarative.Flag("hasHexErr", hasHexErr),
		}
	}}
}

func (p *Page) drawScrollBadge(at declarative.Place) {
	v, _, gridRows, totalRows := p.see.state()
	if v != nil {
		at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, v.topRow, min(gridRows, max(0, totalRows-v.topRow)), totalRows, at.Canvas.Palette, at.Canvas.Palette.Surface)
	}
}

func (p *Page) drawBar(at declarative.Place) {
	v, items, _, _ := p.see.state()
	if v == nil || at.Rect.W < 1 {
		return
	}
	sc, pal, x, y, iw := at.Canvas.Screen, at.Canvas.Palette, at.Rect.X, at.Rect.Y, at.Rect.W
	if v.hexInput {
		sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
		tx := sc.DrawBadge(x, y, x+iw, "HEX #", pal.Bg, pal.Amber, true) + 1
		raw := v.hexBuf.String()
		vis, cur := render.WindowLine(raw, v.hexBuf.Cursor(), max(8, iw-(tx-x)-14))
		sc.DrawTruncated(tx, y, max(4, iw-(tx-x)-12), "> "+vis, pal.Amber, pal.Bg, vt.AttrBold)
		sc.SetCursor(tx+2+cur, y, true)
		if norm, ok := NormalizeHex(raw); ok && iw >= 24 {
			col, px := render.Hex(norm), x+iw-12
			for i := range 4 {
				sc.SetCell(px+i, y, vt.Cell{Rune: '█', FG: col, BG: pal.Bg, Width: 1})
			}
			sc.DrawTruncated(px+5, y, 7, norm, pal.Text, pal.Bg, vt.AttrBold)
		}
		return
	}
	picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", v.editing, v.buf, v.filterMode(at.Snapshot), len(items), len(v.swatches), at.Snapshot == nil || at.Snapshot.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(at.Snapshot, v.editing), pal)
}

func (p *Page) drawGrid(at declarative.Place) {
	v, items, _, _ := p.see.state()
	if v == nil || len(items) == 0 || at.Rect.W < 1 || at.Rect.H < 1 {
		return
	}
	sc, pal, r, cols := at.Canvas.Screen, at.Canvas.Palette, at.Rect, max(1, v.cols)
	cellW := max(10, r.W/cols)
	for row := 0; row < r.H && (v.topRow+row)*cols < len(items); row++ {
		for col := 0; col < cols; col++ {
			idx := (v.topRow+row)*cols + col
			if idx >= len(items) {
				break
			}
			cx, cy, cw, sw, focused := r.X+col*cellW, r.Y+row, cellW-1, items[idx], idx == v.cursor
			bg, attr := pal.Surface, vt.Attr(0)
			if focused {
				bg, attr = pal.FocusBg, vt.AttrBold
				sc.FillRect(render.Rect{X: cx, Y: cy, W: cw, H: 1}, ' ', pal.Text, bg, 0)
				sc.SetCell(cx, cy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			colRGB := swatchColor(sw, v.hexMode, pal)
			sc.SetCell(cx+2, cy, vt.Cell{Rune: '█', FG: colRGB, BG: bg, Width: 1})
			sc.SetCell(cx+3, cy, vt.Cell{Rune: '█', FG: colRGB, BG: bg, Width: 1})
			label, val := sw.Name, sw.Name
			if v.hexMode {
				val = sw.Hex
			}
			if (v.hexMode && strings.EqualFold(sw.Hex, v.current)) || strings.EqualFold(sw.Name, v.current) {
				label += " ●"
			}
			if v.hexMode && cw >= 20 {
				sc.DrawTruncated(cx+5, cy, cw-13, label, pal.Text, bg, attr)
				sc.DrawTruncated(cx+cw-7, cy, 7, sw.Hex, pal.Muted, bg, 0)
			} else {
				sc.DrawTruncated(cx+5, cy, max(4, cw-5), label, pal.Text, bg, attr)
			}
			sc.AddHit(render.HitZone{Rect: render.Rect{X: cx, Y: cy, W: cw, H: 1}, Scope: "modal", Kind: "swatch", ID: val, Index: idx})
		}
	}
}

func (p *Page) drawPreview(at declarative.Place) {
	v, items, _, _ := p.see.state()
	if v == nil || (len(items) == 0 && !v.hexInput) || at.Rect.H < 2 || at.Rect.W < 8 {
		return
	}
	sc, pal, x, y, iw := at.Canvas.Screen, at.Canvas.Palette, at.Rect.X, at.Rect.Y, at.Rect.W
	var sw Swatch
	if v.hexInput {
		if norm, ok := NormalizeHex(v.hexBuf.String()); ok {
			sw = Swatch{Name: "custom", Hex: norm, Group: "Custom"}
		} else {
			sc.DrawTruncated(x, y, iw, "Type a 3- or 6-digit hex color such as #38BDF8 or #F59E0B", pal.Muted, pal.Surface, vt.AttrItalic)
			return
		}
	} else {
		sw = items[max(0, min(v.cursor, len(items)-1))]
	}
	col := swatchColor(sw, v.hexMode, pal)
	for dy := range 2 {
		for dx := range 6 {
			sc.SetCell(x+dx, y+dy, vt.Cell{Rune: '█', FG: col, BG: pal.Surface, Width: 1})
		}
	}
	infoX, val := x+8, sw.Name
	if v.hexMode {
		val = sw.Hex
	}
	sc.DrawTruncated(infoX, y, max(4, iw-8), fmt.Sprintf("%s  ·  %s  (%s)", sw.Name, sw.Hex, sw.Group), pal.Text, pal.Surface, vt.AttrBold)
	cx := sc.DrawBadge(infoX, y+1, x+iw, val, contrastFG(col, pal), col, true) + 2
	cx = sc.DrawTruncated(cx, y+1, max(0, x+iw-cx), "◈ Sample Title", col, pal.Surface, vt.AttrBold) + 2
	if v.current != "" && !strings.EqualFold(v.current, val) {
		sc.DrawTruncated(cx, y+1, max(0, x+iw-cx), "was "+v.current, pal.Muted, pal.Surface, 0)
	}
}
