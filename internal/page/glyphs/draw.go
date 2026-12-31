package glyphs

import (
	"cmp"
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
	view                 *Page
	items                []Glyph
	barH, catH, previewH int
	gridRows, totalRows  int
	centeredSearch       bool
}

func (s *sight) set(v *Page, snap page.Snapshot, items []Glyph, cols, w, h int) {
	barH, catH, previewH, gridRows := v.layoutHeights(snap, w, h)
	cols, totalRows := max(1, cols), 0
	if len(items) > 0 {
		totalRows = max(1, (len(items)+cols-1)/cols)
	}
	s.view, s.items = v, items
	s.barH, s.catH, s.previewH = barH, catH, previewH
	s.gridRows, s.totalRows = gridRows, totalRows
	s.centeredSearch = v.centeredSearchEnabled(snap)
}

func (s *sight) state() (*Page, []Glyph, int, int) { return s.view, s.items, s.gridRows, s.totalRows }
func (s *sight) heights() (int, int, int)          { return s.barH, s.catH, s.previewH }
func (s *sight) isCenteredSearch() bool            { return s.centeredSearch }

func (p *Page) initHost() *Page {
	p.see = &sight{}
	p.host = declarative.New(declarative.Spec{
		View: viewRecord, Arrange: presenter.NewList, Scope: "modal", Read: p.read,
		Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{
			"scrollBadge": p.drawScrollBadge,
			"bar":         p.drawBar,
			"cats":        p.drawCats,
			"grid":        p.drawGrid,
		},
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	items := p.filtered(s)
	v := p.laidOut(s, c.Area.W, c.Area.H, len(items))
	p.see.set(v, s, items, v.cols, c.Area.W, c.Area.H)
	p.host.Draw(c, s)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	v, items, _, _ := p.see.state()
	if v == nil {
		return declarative.Reading{}
	}
	barH, catH, previewH := p.see.heights()
	showPreview := previewH > 0

	foot := p.footerText(v, s)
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
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			declarative.Text("title", title),
			declarative.Flag("empty", len(items) == 0),
			{Name: "barH", Value: value.IntOf(barH)},
			{Name: "catH", Value: value.IntOf(catH)},
			declarative.Flag("showPreview", showPreview),
			{Name: "previewH", Value: value.IntOf(previewH)},
			declarative.Flag("hasPrev", hasPrev),
			declarative.Flag("prevEmpty", prevEmpty),
			declarative.Text("prevBadge", prevBadge),
			declarative.Text("prevMeta", prevMeta),
			declarative.Text("prevSample", prevSample),
			declarative.Text("prevKeywords", prev.Keywords),
			declarative.Text("foot", foot),
		}
	}}
}

func (p *Page) footerText(v *Page, s page.Snapshot) string {
	if v.custom {
		return page.FormatKeyHint(s, " · ",
			page.KeyHint{Label: "CUSTOM GLYPH"},
			page.KeyHint{Label: "type or paste symbol"},
			page.KeyHint{Key: "enter", Label: "apply"},
			page.KeyHint{Key: "esc", Label: "back to grid"},
		)
	}
	if v.editing {
		return page.FormatKeyHint(s, " · ",
			page.KeyHint{Label: "SEARCH"},
			page.KeyHint{Label: "type name or keyword (rocket, lantern, branch…)"},
			page.KeyHint{Key: "enter/esc", Label: "grid"},
		)
	}
	searchKey := cmp.Or(page.KeyForMode(s, "ui.page.command", "minor.trait.filter_bar"), "/")
	return page.FormatKeyHint(s, " · ",
		page.KeyHint{Key: "h/j/k/l", Label: "move"},
		page.KeyHint{Key: "tab", Label: "category"},
		page.KeyHint{Key: searchKey, Label: "search"},
		page.KeyHint{Key: "c", Label: "custom"},
		page.KeyHint{Key: "enter", Label: "pick"},
		page.KeyHint{Key: "esc", Label: "cancel"},
	)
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
	unified := at.Snapshot == nil || at.Snapshot.Flag(domain.UnifiedFilterModesSetting, true)
	if !p.see.isCenteredSearch() || at.Rect.H < 3 || iw < 24 {
		picker.DrawFilterBarRich(sc, x, y, iw, "FILTER", v.editing, v.buf, v.filterMode(at.Snapshot), len(items), len(v.all), unified, picker.FilterModeKey(at.Snapshot, v.editing), pal)
		return
	}
	p.drawCenteredSearchBar(at, v, items, unified)
}

func (p *Page) drawCenteredSearchBar(at declarative.Place, v *Page, items []Glyph, unified bool) {
	sc, pal, x, y, iw := at.Canvas.Screen, at.Canvas.Palette, at.Rect.X, at.Rect.Y, at.Rect.W
	bw := min(iw, max(30, min(68, (iw*60)/100)))
	if iw < 54 {
		bw = min(iw, max(22, iw-2))
	}
	bx := x + (iw-bw)/2
	box := render.Rect{X: bx, Y: y, W: bw, H: 3}

	borderFG := pal.Border
	if v.editing {
		borderFG = pal.Focus
	} else if v.buf.Len() > 0 {
		borderFG = pal.Cyan
	}
	sc.DrawCardBoxHit(box, borderFG, pal.Bg, true, render.HitZone{
		Scope: "modal", Kind: "search", ID: "focus",
	})

	cy := y + 1
	lx := bx + 2
	rx := bx + bw - 2

	iconFG := pal.Muted
	if v.editing {
		iconFG = pal.Focus
	} else if v.buf.Len() > 0 {
		iconFG = pal.Cyan
	}
	sc.DrawTruncated(lx, cy, 2, "🔍", iconFG, pal.Bg, 0)
	tx := lx + 3

	// Clickable clear `×` button when query is non-empty.
	if v.buf.Len() > 0 && rx-tx >= 8 {
		rx -= 3
		sc.DrawTextHit(rx, cy, 3, " × ", pal.Rose, pal.Bg, vt.AttrBold, render.HitZone{
			Scope: "modal", Kind: "search_clear", ID: "clear",
		})
		rx--
	}

	// Subtle live match count pill inside the right edge of the centered search box.
	q := strings.TrimSpace(v.buf.String())
	cntLbl := strconv.Itoa(len(items))
	cntFG := pal.Muted
	if q != "" {
		if len(items) == 1 {
			cntLbl = "1 match"
		} else {
			cntLbl = fmt.Sprintf("%d matches", len(items))
		}
		cntFG = pal.TextDim
		if len(items) == 0 {
			cntFG = pal.Rose
		}
	}
	cntW := runewidth.StringWidth(cntLbl) + 2
	if rx-tx >= cntW+8 {
		rx -= cntW
		sc.DrawBadge(rx, cy, rx+cntW, cntLbl, cntFG, pal.SurfaceHi, false)
		rx--
	}

	// Query text or placeholder inside the centered field.
	fieldW := max(4, rx-tx)
	if v.buf.Len() == 0 {
		sc.DrawTruncated(tx, cy, fieldW, "Search glyphs & emoji…", pal.Muted, pal.Bg, vt.AttrItalic)
		if v.editing {
			sc.SetCursor(tx, cy, true)
		}
	} else {
		vis, visCur := render.WindowLine(v.buf.String(), v.buf.Cursor(), fieldW)
		textFG := pal.Text
		if v.editing {
			textFG = pal.Amber
		}
		sc.DrawTruncated(tx, cy, fieldW, vis, textFG, pal.Bg, vt.AttrBold)
		if v.editing {
			sc.SetCursor(tx+min(visCur, fieldW-1), cy, true)
		}
	}

	// Optional clickable filter-mode pill to the right of the centered search box when room permits.
	if unified {
		matcher := domain.CompileFilterMode(v.filterMode(at.Snapshot), v.buf.String())
		fLabel, fColToken := matcher.PillBadge(picker.FilterModeKey(at.Snapshot, v.editing))
		fW := runewidth.StringWidth(fLabel) + 2
		sideX := bx + bw + 2
		if sideX+fW <= x+iw {
			sc.DrawBadgeHit(sideX, cy, sideX+fW, fLabel, pal.Bg, pal.SemanticColor(fColToken), true, render.HitZone{
				Scope: "modal", Kind: "filter_mode", ID: "cycle",
			})
		}
	}
}

func (p *Page) drawCats(at declarative.Place) {
	v, _, _, _ := p.see.state()
	if v == nil || at.Rect.W < 1 || at.Rect.H < 1 {
		return
	}
	sc, pal, r := at.Canvas.Screen, at.Canvas.Palette, at.Rect
	cx, cy := r.X, r.Y
	maxX := r.X + r.W
	for i, cat := range Categories {
		lbl := categoryTabLabel(cat)
		bw := runewidth.StringWidth(lbl) + 2
		if cx > r.X && cx+bw > maxX {
			cy++
			if cy >= r.Y+r.H {
				break
			}
			cx = r.X
		}
		active := i == v.catIdx
		fg, bg, bold := pal.Muted, pal.SurfaceHi, false
		if active {
			fg, bg, bold = pal.Bg, pal.Cyan, true
		}
		nextX := sc.DrawBadgeHitZone(cx, cy, maxX, lbl, fg, bg, bold, "modal", "cat", strconv.Itoa(i), i)
		cx = nextX + 1
	}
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
			if cx >= r.X+r.W {
				break
			}
			if cx+cw > r.X+r.W {
				cw = r.X + r.W - cx
			}
			bg, symFG, attr := pal.Surface, pal.Cyan, vt.Attr(0)
			if focused {
				bg, symFG, attr = pal.FocusBg, pal.Accent, vt.AttrBold
				sc.FillRect(render.Rect{X: cx, Y: cy, W: cw, H: 1}, ' ', pal.Text, bg, 0)
				sc.SetCell(cx, cy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			symW := max(1, min(2, runewidth.StringWidth(g.Symbol)))
			if cw > 2+symW {
				sc.DrawTruncated(cx+2, cy, symW, g.Symbol, symFG, bg, vt.AttrBold)
			}
			label := g.Name
			if g.Symbol == v.current {
				label += " ●"
			}
			if labelW := cw - 5; labelW > 0 {
				sc.DrawTruncated(cx+5, cy, labelW, label, pal.Text, bg, attr)
			}
			sc.AddHit(render.HitZone{Rect: render.Rect{X: cx, Y: cy, W: cw, H: 1}, Scope: "modal", Kind: "glyph", ID: g.Symbol, Index: idx})
		}
	}
}
