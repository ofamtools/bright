package glyphs

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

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
	items               []Glyph
	gridRows, totalRows int
}

func (s *sight) set(v *Page, items []Glyph, cols, h int) {
	bodyH, previewH := max(1, h-7), 0
	if bodyH >= 7 {
		previewH = 4
	}
	cols, totalRows := max(1, cols), 0
	if len(items) > 0 {
		totalRows = max(1, (len(items)+cols-1)/cols)
	}
	s.view, s.items, s.gridRows, s.totalRows = v, items, max(1, bodyH-previewH), totalRows
}

func (s *sight) state() (*Page, []Glyph, int, int) { return s.view, s.items, s.gridRows, s.totalRows }

func (p *Page) initHost() *Page {
	p.see = &sight{}
	p.host = declarative.New(declarative.Spec{
		View: viewRecord, Arrange: presenter.NewList, Scope: "modal", Read: p.read,
		Do:       func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{"scrollBadge": p.drawScrollBadge, "bar": p.drawBar, "grid": p.drawGrid},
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
	showPreview, previewH := v.lastH-7 >= 7, 0
	if showPreview {
		previewH = 4
	}
	lines := make([]declarative.Line, len(Categories))
	for i, cat := range Categories {
		lbl, active := " "+cat+" ", i == v.catIdx
		lines[i] = declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field {
			return []value.Field{declarative.Text("label", lbl), declarative.Flag("active", active)}
		}}
	}
	foot := "h/j/k/l move · tab category · / filter · c custom · enter pick · esc cancel"
	if v.custom {
		foot = "CUSTOM GLYPH · type or paste symbol · enter apply · esc back to table"
	} else if v.editing {
		foot = "FILTER · type name or keyword (star, git, arrow…) · enter/esc normal, then enter pick"
	}
	var prev Glyph
	if v.custom {
		prev = Glyph{Symbol: strings.TrimSpace(v.customBuf.String()), Name: "custom", Category: "Custom"}
	} else if len(items) > 0 {
		prev = items[max(0, min(v.cursor, len(items)-1))]
	}
	hasPrev := prev.Symbol != "" && (len(items) > 0 || v.custom)
	prevEmpty := v.custom && prev.Symbol == ""
	prevBadge, prevMeta, prevSample := "", "", ""
	if hasPrev {
		r, _ := utf8.DecodeRuneInString(prev.Symbol)
		prevBadge = "  " + prev.Symbol + "  "
		prevMeta = fmt.Sprintf("%s  ·  %s  ·  U+%04X  ·  %d-cell", prev.Name, prev.Category, r, max(1, runewidth.StringWidth(prev.Symbol)))
		prevSample = fmt.Sprintf("%s Sample Noun   ·   %s Project Title", prev.Symbol, prev.Symbol)
	}
	title := fmt.Sprintf("◈ %s  (%d / %d)", v.title, len(items), len(v.all))
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		return []value.Field{
			declarative.Text("title", title), declarative.Flag("empty", len(items) == 0),
			declarative.Flag("showPreview", showPreview), {Name: "previewH", Value: value.IntOf(previewH)},
			declarative.Flag("hasPrev", hasPrev), declarative.Flag("prevEmpty", prevEmpty),
			declarative.Text("prevBadge", prevBadge), declarative.Text("prevMeta", prevMeta),
			declarative.Text("prevSample", prevSample), declarative.Text("prevKeywords", prev.Keywords),
			declarative.Text("foot", foot),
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
	if v.custom {
		sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
		tx := sc.DrawBadge(x, y, x+iw, "CUSTOM", pal.Bg, pal.Amber, true) + 1
		vis, cur := render.WindowLine(v.customBuf.String(), v.customBuf.Cursor(), max(6, iw-(tx-x)-4))
		sc.DrawTruncated(tx, y, max(4, iw-(tx-x)-2), "> "+vis, pal.Amber, pal.Bg, vt.AttrBold)
		sc.SetCursor(tx+2+cur, y, true)
		return
	}
	picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", v.editing, v.buf, v.filterMode(at.Snapshot), len(items), len(v.all), at.Snapshot == nil || at.Snapshot.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(at.Snapshot, v.editing), pal)
}

func (p *Page) drawGrid(at declarative.Place) {
	v, items, _, totalRows := p.see.state()
	if v == nil || len(items) == 0 || at.Rect.W < 1 || at.Rect.H < 1 {
		return
	}
	sc, pal, r, cols := at.Canvas.Screen, at.Canvas.Palette, at.Rect, max(1, v.cols)
	cellW := max(10, r.W/cols)
	for row := 0; row < r.H && v.topRow+row < totalRows; row++ {
		for col := 0; col < cols; col++ {
			idx := col*totalRows + v.topRow + row
			if idx >= len(items) {
				break
			}
			cx, cy, cw, g, focused := r.X+col*cellW, r.Y+row, cellW-1, items[idx], idx == v.cursor
			bg, symFG, attr := pal.Surface, pal.Cyan, vt.Attr(0)
			if focused {
				bg, symFG, attr = pal.FocusBg, pal.Accent, vt.AttrBold
				sc.FillRect(render.Rect{X: cx, Y: cy, W: cw, H: 1}, ' ', pal.Text, bg, 0)
				sc.SetCell(cx, cy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			sc.DrawTruncated(cx+2, cy, 2, g.Symbol, symFG, bg, vt.AttrBold)
			label := g.Name
			if g.Symbol == v.current {
				label += " ●"
			}
			sc.DrawTruncated(cx+5, cy, max(3, cw-5), label, pal.Text, bg, attr)
			sc.AddHit(render.HitZone{Rect: render.Rect{X: cx, Y: cy, W: cw, H: 1}, Scope: "modal", Kind: "glyph", ID: g.Symbol, Index: idx})
		}
	}
}
