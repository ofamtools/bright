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

// minRightDots is the least room that a right-aligned dot strip needs.
const minRightDots = 3

// rightDots is rec's right-aligned dot strip within avail cells. Its width is 0 when there
// is nothing to draw: rec has no dots, dots are off, or the room is too tight.
func rightDots(rec domain.Record, avail int, s Snapshot) ([]domain.DotSpec, render.DotRenderOptions, int) {
	if s == nil || rec.Kind == "" || rec.ID == "" || avail < minRightDots {
		return nil, render.DotRenderOptions{}, 0
	}
	dots, opts := s.Dots(rec)
	if opts.Style == domain.DotStyleLabels {
		avail = min(avail, 28)
	}
	opts.EmptyHint = ""
	return dots, opts, render.DotStripWidth(dots, avail, opts)
}

// RightDotsWidth is the room that the widest right-aligned dot strip of recs needs, at most
// maxW. A list with columns keeps it free on every row, so that its columns line up.
func RightDotsWidth(recs []domain.Record, maxW int, s Snapshot) int {
	widest := 0
	for _, rec := range recs {
		_, _, w := rightDots(rec, maxW, s)
		widest = max(widest, w)
	}
	if widest == 0 {
		return 0
	}
	return max(minRightDots, widest)
}

// DrawRightDots right-aligns a compact dot strip for rec ending at rightX without crossing
// minX, returning the new right boundary (with a 2-cell gap) for preceding row content.
// When rec has no dots, dots are off, or space is too tight, rightX is returned unchanged.
func DrawRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	return drawRightDots(scr, minX, rightX, y, rec, false, bg, pal, s)
}

// DrawMutedRightDots is DrawRightDots for a dimmed row.
func DrawMutedRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	return drawRightDots(scr, minX, rightX, y, rec, true, bg, pal, s)
}

func drawRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, muted bool, bg vt.Color, pal render.Palette, s Snapshot) int {
	dots, opts, w := rightDots(rec, rightX-minX-2, s)
	if w == 0 {
		return rightX
	}
	opts.RowBG, opts.Muted = bg, muted
	render.DrawDotStrip(scr, rightX-w, y, w, dots, pal, opts)
	return rightX - w - 2
}
