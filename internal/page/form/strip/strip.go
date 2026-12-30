// Package strip draws one row of icons side by side, with a `+` at its end and the name of the
// chosen one next to it.
package strip

import (
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Glyph is one icon of a strip.
type Glyph struct {
	ID       string
	Rune     rune
	Color    vt.Color
	Selected bool
}

// Row is a strip with its label and where it goes. The cursor is on a glyph, or on the `+` when
// it is len(Glyphs).
type Row struct {
	X, Y, W        int
	LabelW, StripW int
	Label, Summary string
	HitKind        string
	Glyphs         []Glyph
	Cursor         int
	Active         bool
	BG             vt.Color
}

// gap is the empty cell between the last glyph and the `+`.
func (r Row) gap() int { return min(1, len(r.Glyphs)) }

// cellOf is the cell of the strip in which a glyph or the `+` stands.
func (r Row) cellOf(item int) int {
	if item >= len(r.Glyphs) {
		return len(r.Glyphs) + r.gap()
	}
	return item
}

// Draw draws the row and makes each glyph and the `+` clickable.
func (r Row) Draw(sc *render.Screen, pal render.Palette) {
	baseBG := r.BG
	if baseBG.IsDefault() {
		baseBG = pal.Surface
	}
	rowBG, lblFG := baseBG, pal.TextDim
	if r.Active {
		rowBG, lblFG = pal.FocusBg, pal.Text
	}
	sc.FillRect(render.Rect{X: r.X - 1, Y: r.Y, W: r.W + 2, H: 1}, ' ', pal.Text, rowBG, 0)
	if r.Active {
		sc.SetCell(r.X-1, r.Y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
	}
	sc.DrawTruncated(r.X+1, r.Y, r.LabelW-1, r.Label, lblFG, rowBG, vt.AttrBold)

	// The window is as wide as the strip needs, while the summary keeps its room.
	total := r.cellOf(len(r.Glyphs)) + 1
	most := max(4, min(total, r.StripW))
	if r.StripW > 16 {
		most = min(total, max(10, r.StripW/2))
	}
	start, end := window(total, r.cellOf(r.Cursor), most)
	cx := r.X + r.LabelW + 1
	right := cx + r.StripW
	if start > 0 && cx < right {
		cx = sc.DrawText(cx, r.Y, 1, "‹", pal.Muted, rowBG, 0)
	}
	for cell := start; cell < end && cx < right; cell++ {
		if cell < len(r.Glyphs) {
			r.drawItem(sc, cx, cell, r.Glyphs[cell], rowBG, pal)
		} else if cell == total-1 {
			r.drawItem(sc, cx, len(r.Glyphs), Glyph{ID: "+", Rune: '+', Color: pal.Emerald}, rowBG, pal)
		}
		cx++
	}
	if end < total && cx < right {
		cx = sc.DrawText(cx, r.Y, 1, "›", pal.Muted, rowBG, 0)
	}
	if cx+3 < right {
		sc.SetCell(cx+1, r.Y, vt.Cell{Rune: '·', FG: pal.Border, BG: rowBG, Width: 1})
		r.drawSummary(sc, cx+3, right, rowBG, pal)
	} else if cx+2 < right {
		r.drawSummary(sc, cx+2, right, rowBG, pal)
	}
}

func (r Row) drawItem(sc *render.Screen, x, item int, g Glyph, rowBG vt.Color, pal render.Palette) {
	fg, bg := g.Color, rowBG
	switch {
	case r.Active && item == r.Cursor:
		fg, bg = pal.Bg, pal.Focus
	case g.Selected:
		fg, bg = pal.Bg, g.Color
	}
	sc.SetCell(x, r.Y, vt.Cell{Rune: g.Rune, FG: fg, BG: bg, Attrs: vt.AttrBold, Width: 1})
	sc.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: r.Y, W: 1, H: 1}, Scope: "modal", Kind: r.HitKind, ID: g.ID, Index: item})
}

func (r Row) drawSummary(sc *render.Screen, x, right int, rowBG vt.Color, pal render.Palette) {
	fg, attrs := pal.TextDim, vt.Attr(0)
	if r.Summary == "(none)" {
		fg, attrs = pal.Muted, vt.AttrItalic
	} else if r.Active {
		fg = pal.Text
	}
	sc.DrawTruncated(x, r.Y, right-x, r.Summary, fg, rowBG, attrs)
}

// window is the part of total cells that is in view when only most fit.
func window(total, cursor, most int) (int, int) {
	if total <= most || most <= 0 {
		return 0, total
	}
	cursor = max(0, min(cursor, total-1))
	// Reserve up to 2 cells for ‹ and › indicators when scrolling.
	vis := max(1, most-2)
	start := max(0, cursor-vis/2)
	end := min(total, start+vis)
	if end-start < vis {
		start = max(0, end-vis)
	}
	return start, end
}
