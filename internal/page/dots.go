package page

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

// DotRows reports how many vertical lines a record's inline dot strip needs:
// 0 when hidden/empty/errored, the strip rows (1 in line mode or 1 per noun kind in
// by_type mode), plus 1 row when a dot on rec is focused.
func DotRows(rec domain.Record, s Snapshot) int {
	if s == nil || rec.Kind == "" || rec.ID == "" {
		return 0
	}
	dots, opts := s.Dots(rec)
	strip := render.DotStripRows(dots, opts)
	if strip == 0 {
		return 0
	}
	if dotFocused(dots, opts) && !opts.Loading {
		return strip + 1
	}
	return strip
}

// DotPadLines returns newlines reserving rows vertical lines in a wrapped text spacer.
func DotPadLines(rows int) string {
	if rows <= 1 {
		return ""
	}
	return strings.Repeat("\n", rows-1)
}

// HoldsDotFocus reports whether the focused dot is one of rec's own, so that rec's strip has
// the line that describes it.
func HoldsDotFocus(rec domain.Record, s Snapshot) bool {
	if s == nil || rec.Kind == "" || rec.ID == "" {
		return false
	}
	dots, opts := s.Dots(rec)
	return dotFocused(dots, opts) && !opts.Loading
}

// dotFocused reports whether one of these dots has the focus.
func dotFocused(dots []domain.DotSpec, opts render.DotRenderOptions) bool {
	return opts.FocusIdx >= 0 && opts.FocusIdx < len(dots)
}

// DrawInlineDotsStrip paints only rec's dot strip rows (no focused detail line) within
// maxRows and returns the number of vertical rows drawn.
func DrawInlineDotsStrip(scr *render.Screen, x, y, w, maxRows int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	if maxRows <= 0 || s == nil || rec.Kind == "" || rec.ID == "" || w < 1 {
		return 0
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	return render.DrawDotStripLines(scr, x, y, w, maxRows, dots, pal, opts)
}

// DrawInlineDots paints rec's dot strip within rows, and when a dot on rec is focused and
// rows >= 2, paints the focused dot's detail line directly beneath the strip rows.
func DrawInlineDots(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) {
	if rows <= 0 || s == nil || rec.Kind == "" || rec.ID == "" || w < 1 {
		return
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	hasDetail := rows >= 2 && dotFocused(dots, opts) && !opts.Loading
	stripBudget := rows
	if hasDetail {
		stripBudget--
	}
	drawn := render.DrawDotStripLines(scr, x, y, w, stripBudget, dots, pal, opts)
	if hasDetail {
		if dot, ok := s.FocusedDot(); ok {
			render.DrawDotDetail(scr, x, y+drawn, w, dot, pal, bg)
		}
	}
}

// DrawDetailDots draws rec's inline dot strip (and focused dot detail when active) inside a
// detail, preview, or header section, returning the number of rows consumed.
func DrawDetailDots(scr *render.Screen, x, y, w int, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	rows := DotRows(rec, s)
	if rows == 0 {
		return 0
	}
	DrawInlineDots(scr, x, y, w, rows, rec, bg, pal, s)
	return rows
}

// DrawDetailDotsIn draws rec's inline dot strip clamped to r.H vertical rows, returning
// the number of rows consumed. A painter passes its Clip: its Rect is as tall as the whole
// strip, also where the panel around it is shorter.
func DrawDetailDotsIn(scr *render.Screen, r render.Rect, rec domain.Record, bg vt.Color, pal render.Palette, s Snapshot) int {
	rows := min(r.H, DotRows(rec, s))
	if rows <= 0 || r.W < 1 {
		return 0
	}
	DrawInlineDots(scr, r.X, r.Y, r.W, rows, rec, bg, pal, s)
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
	opts.Layout = domain.DotLayoutLine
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
