package page

import (
	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

// DotRows reports how many vertical lines a record's inline dot strip needs:
// 0 when hidden/empty/errored, 1 for the strip, or 2 when a dot on rec is focused.
func DotRows(rec domain.Record, s Snapshot) int {
	if s == nil || rec.Kind == "" || rec.ID == "" {
		return 0
	}
	dots, opts := s.Dots(rec)
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" {
		return 0
	}
	if dotFocused(dots, opts) {
		return 2
	}
	if len(dots) == 0 && !opts.Loading {
		return 0
	}
	return 1
}

// dotFocused reports whether one of these dots has the focus.
func dotFocused(dots []domain.DotSpec, opts render.DotRenderOptions) bool {
	return opts.FocusIdx >= 0 && opts.FocusIdx < len(dots)
}

// DrawInlineDots paints rec's dot strip on row y, and when rows >= 2 and a dot on rec
// is focused, paints the focused dot's detail line on y+1.
func DrawInlineDots(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) {
	if rows <= 0 || s == nil || rec.Kind == "" || rec.ID == "" || w < 1 {
		return
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	render.DrawDotStrip(scr, x, y, w, dots, pal, opts)
	if rows >= 2 && dotFocused(dots, opts) {
		if dot, ok := s.FocusedDot(); ok {
			render.DrawDotDetail(scr, x, y+1, w, dot, pal, bg)
		}
	}
}

// DrawDetailDots draws rec's inline dot strip (and focused dot detail when active) inside a
// detail, preview, or header section, returning the number of rows consumed (0, 1, or 2).
func DrawDetailDots(scr *render.Screen, x, y, w int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	rows := DotRows(rec, s)
	if rows == 0 {
		return 0
	}
	DrawInlineDots(scr, x, y, w, rows, rec, bg, pal, s)
	return rows
}

// DrawRightDots right-aligns a compact dot strip for rec ending at rightX without crossing
// minX, returning the new right boundary (with a 2-cell gap) for preceding row content.
// When rec has no dots, dots are off, or space is too tight, rightX is returned unchanged.
func DrawRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	if s == nil || rec.Kind == "" || rec.ID == "" {
		return rightX
	}
	avail := rightX - minX - 2
	if avail < 3 {
		return rightX
	}
	dots, opts := s.Dots(rec)
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" || len(dots) == 0 {
		return rightX
	}
	opts.RowBG = bg
	opts.EmptyHint = ""
	maxW := avail
	if opts.Style == domain.DotStyleLabels {
		maxW = min(avail, 28)
	}
	stripW := render.DotStripWidth(dots, maxW, opts)
	if stripW <= 0 || stripW > avail {
		return rightX
	}
	startX := rightX - stripW
	render.DrawDotStrip(scr, startX, y, stripW, dots, pal, opts)
	return startX - 2
}
