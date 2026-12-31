package page

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// DotSource provides one strip, either from a live Snapshot or from an
// already projected row. Both use the same measurement and paint path.
type DotSource interface {
	Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions)
}

// minRightDots is the least room that a right-aligned dot strip needs.
const minRightDots = 3

// rightDots is rec's right-aligned dot strip within avail cells. Its width is 0 when there
// is nothing to draw: rec has no dots, dots are off, or the room is too tight.
func rightDots(rec domain.Record, avail int, s DotSource) ([]domain.DotSpec, render.DotRenderOptions, int) {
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
func DrawRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, bg vt.Color, pal render.Palette, s DotSource) int {
	return drawRightDots(scr, minX, rightX, y, rec, false, bg, pal, s)
}

// DrawMutedRightDots is DrawRightDots for a dimmed row.
func DrawMutedRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, bg vt.Color, pal render.Palette, s DotSource) int {
	return drawRightDots(scr, minX, rightX, y, rec, true, bg, pal, s)
}

func drawRightDots(scr *render.Screen, minX, rightX, y int, rec domain.Record, muted bool, bg vt.Color, pal render.Palette, s DotSource) int {
	dots, opts, w := rightDots(rec, rightX-minX-2, s)
	if w == 0 {
		return rightX
	}
	opts.RowBG, opts.Muted = bg, muted
	render.DrawDotStrip(scr, rightX-w, y, w, dots, pal, opts)
	return rightX - w - 2
}
