package themepick

import (
	"cmp"
	_ "embed"
	"fmt"
	"strconv"
	"strings"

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

type tokenRow struct {
	label, prop, hex string
	col              vt.Color
	dflt             bool
}

type sight struct {
	view           *Page
	items, visible []entry
	area           render.Rect
}

func (s *sight) set(v *Page, items []entry, area render.Rect) {
	s.view, s.items, s.area = v, items, area
}
func (s *sight) setVisible(vis []entry)                  { s.visible = vis }
func (s *sight) snapshot() (*Page, []entry, render.Rect) { return s.view, s.items, s.area }
func (s *sight) visibleAt(i int) (entry, bool) {
	if i < 0 || i >= len(s.visible) {
		return entry{}, false
	}
	return s.visible[i], true
}

func (p *Page) initHost() *Page {
	p.see = &sight{}
	p.host = declarative.New(declarative.Spec{
		View: viewRecord, Arrange: presenter.NewList, Scope: "modal", Read: p.read,
		Do:       func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{"filter": p.drawFilter, "dots": p.drawDots, "preview": p.drawPreview},
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	items := p.filtered(s)
	p.see.set(p.laidOut(c.Area.W, c.Area.H, len(items)), items, c.Area)
	p.host.Draw(c, s)
}

func (p *Page) read(page.Snapshot) declarative.Reading {
	v, items, box := p.see.snapshot()
	if v == nil {
		return declarative.Reading{}
	}
	iw, bodyH := max(8, box.W-4), max(1, box.H-bodyChrome)
	twoPane := iw >= twoPaneWidth
	listH := listHeight(box.W, bodyH, len(items))
	listW := iw
	if twoPane {
		listW = max(22, min(34, iw*38/100))
	}
	maxRows, cur, start := max(1, listH-1), v.rows.At(len(items)), v.rows.Top()
	var vis []entry
	var lines []declarative.Line
	for i := start; i < len(items) && i < start+maxRows; i++ {
		e := items[i]
		vis = append(vis, e)
		label := e.title
		if e.id == v.current && !e.empty {
			label += " ★"
		}
		sel, empty, hasDots := i == cur, e.empty, !e.empty && listW >= 18
		lines = append(lines, declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field {
			return []value.Field{declarative.Text("label", label), declarative.Flag("sel", sel), declarative.Flag("empty", empty), declarative.Flag("hasDots", hasDots)}
		}})
	}
	p.see.setVisible(vis)

	foot := "j/k preview theme · / filter · enter apply · esc cancel"
	if v.insert {
		foot = "FILTER · type theme name · enter/esc normal, then enter apply"
	}
	title := fmt.Sprintf("◐ %s  (%d / %d)", v.title, len(items), len(v.entries))
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		return []value.Field{
			declarative.Text("title", title), declarative.Flag("twoPane", twoPane),
			{Name: "listH", Value: value.IntOf(listH)}, declarative.Flag("showPreview", bodyH-listH >= 4),
			declarative.Text("foot", foot),
		}
	}}
}

func (p *Page) drawFilter(at declarative.Place) {
	v, items, _ := p.see.snapshot()
	if v == nil || at.Rect.W < 1 {
		return
	}
	picker.DrawFilterBarRich(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, "FILTER", v.insert, v.buf, v.filterMode(at.Snapshot), len(items), len(v.entries), at.Snapshot == nil || at.Snapshot.Flag(domain.UnifiedFilterModesSetting, true), picker.FilterModeKey(at.Snapshot, v.insert), at.Canvas.Palette)
}

func (p *Page) drawDots(at declarative.Place) {
	e, ok := p.see.visibleAt(at.Line)
	if !ok || e.empty || at.Rect.W < 4 {
		return
	}
	prev := render.PaletteFromRecord(e.rec)
	for j, col := range []vt.Color{prev.Bg, prev.Surface, prev.Accent, prev.Text} {
		at.Canvas.Screen.SetCell(at.Rect.X+j, at.Rect.Y, vt.Cell{Rune: '█', FG: col, BG: at.Back, Width: 1})
	}
}

func (p *Page) drawPreview(at declarative.Place) {
	v, items, _ := p.see.snapshot()
	if v == nil || len(items) == 0 || at.Rect.H < 2 || at.Rect.W < 10 {
		return
	}
	sc, pal, area := at.Canvas.Screen, at.Canvas.Palette, at.Rect
	e := items[v.rows.At(len(items))]
	if e.empty {
		sc.DrawTruncated(area.X, area.Y, area.W, "No Theme Override", pal.Text, pal.Surface, vt.AttrBold)
		sc.DrawTruncated(area.X, area.Y+2, area.W, "Clears this theme reference so it inherits the active global theme.", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	prev, y := render.PaletteFromRecord(e.rec), area.Y
	cx := sc.DrawTruncated(area.X, y, max(4, area.W-12), e.title, pal.Text, pal.Surface, vt.AttrBold)
	if e.id == v.current {
		sc.DrawBadge(cx+2, y, area.X+area.W, "ACTIVE", pal.Bg, pal.Emerald, true)
	}
	y += 2

	tokens, cols := themeTokens(e.rec, prev), 1
	if area.W >= 46 {
		cols = 2
	}
	tokenRows := (len(tokens) + cols - 1) / cols
	maxTokenRows := max(1, min(tokenRows, area.H-2))
	if area.H >= 13 {
		maxTokenRows = min(tokenRows, max(5, area.H-8))
	}
	colW := area.W / cols
	for i, tok := range tokens {
		r, col := i%max(1, maxTokenRows), i/max(1, maxTokenRows)
		if col >= cols || y+r >= area.Y+area.H {
			continue
		}
		tx, tw := area.X+col*colW, colW-1
		sc.SetCell(tx, y+r, vt.Cell{Rune: '█', FG: tok.col, BG: pal.Surface, Width: 1})
		sc.SetCell(tx+1, y+r, vt.Cell{Rune: '█', FG: tok.col, BG: pal.Surface, Width: 1})
		label := fmt.Sprintf(" %-9s %s", tok.label, tok.hex)
		if tok.dflt && tw >= 22 {
			label += " ·"
		}
		sc.DrawTruncated(tx+2, y+r, max(2, tw-2), label, pal.TextDim, pal.Surface, 0)
	}
	if cardY, cardH := y+maxTokenRows+1, area.Y+area.H-(y+maxTokenRows+1); cardH >= 5 && area.W >= 18 {
		drawLiveCard(sc, render.Rect{X: area.X, Y: cardY, W: area.W, H: min(cardH, 9)}, e.title, prev)
	}
}

func drawLiveCard(sc *render.Screen, r render.Rect, name string, prev render.Palette) {
	sc.DrawBox(r, prev.Border, prev.Bg, true)
	ix, iw, y := r.X+2, max(4, r.W-4), r.Y+1
	if y >= r.Y+r.H-1 {
		return
	}
	sc.FillRect(render.Rect{X: r.X + 1, Y: y, W: max(0, r.W-2), H: 1}, ' ', prev.Text, prev.Surface, 0)
	hx := sc.DrawTruncated(ix, y, max(4, iw-14), "◈ "+name, prev.Accent, prev.Surface, vt.AttrBold) + 2
	hx = sc.DrawTruncated(hx, y, max(0, r.X+r.W-2-hx), "Tasks", prev.Text, prev.Surface, vt.AttrBold) + 2
	sc.DrawTruncated(hx, y, max(0, r.X+r.W-2-hx), "Agents", prev.Muted, prev.Surface, 0)
	if y++; y < r.Y+r.H-1 {
		sc.DrawTruncated(ix, y, iw, "  ◆ Build visual color & glyph pickers", prev.Text, prev.Bg, 0)
		y++
	}
	if y < r.Y+r.H-1 {
		sc.FillRect(render.Rect{X: r.X + 1, Y: y, W: max(0, r.W-2), H: 1}, ' ', prev.Text, prev.FocusBg, 0)
		sc.SetCell(r.X+1, y, vt.Cell{Rune: '▌', FG: prev.Focus, BG: prev.FocusBg, Width: 1})
		sc.DrawTruncated(ix, y, iw, "★ Preview active theme live", prev.Text, prev.FocusBg, vt.AttrBold)
		y++
	}
	if y < r.Y+r.H-1 {
		sc.FillRect(render.Rect{X: r.X + 1, Y: y, W: max(0, r.W-2), H: 1}, ' ', prev.Muted, prev.Surface, 0)
		sx := sc.DrawTruncated(ix, y, max(4, iw/2), "● accent", prev.Accent, prev.Surface, vt.AttrBold) + 2
		sx = sc.DrawTruncated(sx, y, max(0, r.X+r.W-2-sx), "● incoming", prev.Incoming, prev.Surface, 0) + 2
		sc.DrawTruncated(sx, y, max(0, r.X+r.W-2-sx), "● unassigned", prev.NoProject, prev.Surface, 0)
		y++
	}
	if y < r.Y+r.H-1 {
		sc.DrawTruncated(ix, y, iw, "3 records · muted copy · preview only", prev.Muted, prev.Bg, vt.AttrItalic)
	}
}

func themeTokens(rec domain.Record, prev render.Palette) []tokenRow {
	defs := []struct {
		label, prop string
		col         vt.Color
	}{
		{"Bg", "bg", prev.Bg}, {"Surface", "surface", prev.Surface}, {"Accent", "accent", prev.Accent},
		{"Focus", "focus", prev.Focus}, {"FocusBg", "focusBg", prev.FocusBg}, {"Text", "text", prev.Text},
		{"Muted", "muted", prev.Muted}, {"Incoming", "incoming", prev.Incoming}, {"NoProject", "noProject", prev.NoProject},
	}
	out := make([]tokenRow, len(defs))
	for i, d := range defs {
		raw := strings.TrimSpace(rec.StringProp(d.prop))
		out[i] = tokenRow{label: d.label, prop: d.prop, hex: cmp.Or(strings.ToUpper(raw), formatHex(d.col)), col: d.col, dflt: raw == ""}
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
