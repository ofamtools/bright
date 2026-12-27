package searchbox

import (
	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// HighlightStyle returns a high-contrast semantic highlight style (fg, bg, attrs)
// that NEVER collides with the exclusive pal.Focus accent color.
func HighlightStyle(fg, bg vt.Color, attrs vt.Attr, pal render.Palette) (vt.Color, vt.Color, vt.Attr) {
	hlFG := pal.Amber
	if hlFG == pal.Focus || hlFG.IsDefault() {
		for _, cand := range []vt.Color{pal.Cyan, pal.Emerald, pal.Text} {
			if cand != pal.Focus && !cand.IsDefault() {
				hlFG = cand
				break
			}
		}
	}
	hlBG := bg
	if bg != pal.FocusBg && !pal.RunningBg.IsDefault() && pal.RunningBg != pal.Focus && pal.RunningBg != pal.FocusBg {
		hlBG = pal.RunningBg
	}
	return hlFG, hlBG, attrs | vt.AttrBold | vt.AttrUnderline
}

// DrawHighlighted draws text truncated to maxWidth cells while highlighting any
// rune positions covered by spans using a non-Focus semantic style.
// When highlight is false or spans is empty, it delegates directly to sc.DrawTruncated.
func DrawHighlighted(
	sc *render.Screen,
	x, y, maxWidth int,
	text string,
	fg, bg vt.Color,
	attrs vt.Attr,
	spans []domain.Span,
	pal render.Palette,
	highlight bool,
) int {
	if maxWidth <= 0 {
		return x
	}
	if !highlight || len(spans) == 0 {
		return sc.DrawTruncated(x, y, maxWidth, text, fg, bg, attrs)
	}
	sw, sh := sc.Size()
	if y < 0 || y >= sh {
		return x
	}
	limit := min(x+maxWidth, sw)
	if limit <= x {
		return x
	}
	needsEllipsis := runewidth.StringWidth(text) > maxWidth
	if needsEllipsis && maxWidth == 1 {
		return sc.DrawText(x, y, 1, "…", fg, bg, attrs)
	}
	drawLimit := limit
	if needsEllipsis {
		drawLimit = min(x+maxWidth-1, sw)
	}

	hlFG, hlBG, hlAttrs := HighlightStyle(fg, bg, attrs, pal)
	cx := x
	runeIdx := 0
	for _, r := range text {
		if r == '\n' || r == '\r' {
			break
		}
		if r == '\t' {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			runeIdx++
			continue
		}
		if cx+rw > drawLimit {
			break
		}
		cfg, cbg, cattr := fg, bg, attrs
		if domain.SpanContains(spans, runeIdx) {
			cfg, cbg, cattr = hlFG, hlBG, hlAttrs
		}
		if cx >= 0 {
			sc.SetCell(cx, y, vt.Cell{Rune: r, FG: cfg, BG: cbg, Attrs: cattr, Width: uint8(rw)})
			if rw == 2 && cx+1 < drawLimit {
				sc.SetCell(cx+1, y, vt.Cell{Rune: 0, FG: cfg, BG: cbg, Attrs: cattr, Width: 0})
			}
		}
		cx += rw
		runeIdx++
	}
	if needsEllipsis && cx < limit {
		sc.SetCell(cx, y, vt.Cell{Rune: '…', FG: fg, BG: bg, Attrs: attrs, Width: 1})
		cx++
	}
	return cx
}

// MarkMatches gives the cells of a text that is already drawn at x the highlight where spans
// cover it. It is for a text with looks of its own, such as pills. text is what the cells say.
func MarkMatches(sc *render.Screen, x, y, maxWidth int, text string, spans []domain.Span, pal render.Palette) {
	if len(spans) == 0 {
		return
	}
	at, limit, i := x, x+maxWidth, 0
	for _, r := range text {
		w := runewidth.RuneWidth(r)
		if at+w > limit {
			return
		}
		if domain.SpanContains(spans, i) {
			for col := at; col < at+w; col++ {
				cell := sc.CellAt(col, y)
				cell.FG, cell.BG, cell.Attrs = HighlightStyle(cell.FG, cell.BG, cell.Attrs, pal)
				sc.SetCell(col, y, cell)
			}
		}
		at += w
		i++
	}
}
