package render

import (
	"math"

	"ofam.dev/o-term/vt"
)

// DrawCardBoxHit draws a rounded card box and registers hit when hit.Kind is non-empty.
func (s *Screen) DrawCardBoxHit(r Rect, borderFG, fillBG vt.Color, fill bool, hit HitZone) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	s.DrawBox(r, borderFG, fillBG, fill)
	if hit.Kind != "" {
		hit.Rect = r
		s.AddHit(hit)
	}
}

// DrawFilterChipHit draws a filter/sort chip and registers hit across its exact rendered bounds.
func (s *Screen) DrawFilterChipHit(x, y, maxX int, label string, active bool, pal Palette, hit HitZone) int {
	endX := s.DrawFilterChip(x, y, maxX, label, active, pal)
	if endX > x && hit.Kind != "" {
		hit.Rect = Rect{X: x, Y: y, W: endX - x, H: 1}
		s.AddHit(hit)
	}
	return endX
}

// DrawBadgeHit draws a padded badge/button pill and registers hit across its exact rendered bounds.
func (s *Screen) DrawBadgeHit(x, y, maxX int, label string, fg, bg vt.Color, bold bool, hit HitZone) int {
	endX := s.DrawBadge(x, y, maxX, label, fg, bg, bold)
	if endX > x && hit.Kind != "" {
		hit.Rect = Rect{X: x, Y: y, W: endX - x, H: 1}
		s.AddHit(hit)
	}
	return endX
}

// DrawTextHit draws truncated text and registers hit across its rendered bounds when hit.Kind is non-empty.
func (s *Screen) DrawTextHit(x, y, maxW int, text string, fg, bg vt.Color, attrs vt.Attr, hit HitZone) int {
	endX := s.DrawTruncated(x, y, maxW, text, fg, bg, attrs)
	if endX > x && hit.Kind != "" {
		hit.Rect = Rect{X: x, Y: y, W: endX - x, H: 1}
		s.AddHit(hit)
	}
	return endX
}

// DrawProgressBar renders a horizontal visual bar of width cells.
// When pct < 0, it draws a muted dashed unavailable track.
func (s *Screen) DrawProgressBar(x, y, width int, pct float64, fillFG, trackFG, bg vt.Color) {
	if width <= 0 {
		return
	}
	if pct < 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
		for i := 0; i < width; i++ {
			ch := '─'
			if i%2 == 1 {
				ch = ' '
			}
			s.SetCell(x+i, y, vt.Cell{Rune: ch, FG: trackFG, BG: bg, Width: 1})
		}
		return
	}
	clamped := math.Max(0, math.Min(100, pct))
	filled := int(math.Round(clamped / 100.0 * float64(width)))
	if clamped > 0 && filled == 0 {
		filled = 1
	}
	for i := 0; i < width; i++ {
		if i < filled {
			s.SetCell(x+i, y, vt.Cell{Rune: '━', FG: fillFG, BG: bg, Width: 1, Attrs: vt.AttrBold})
		} else {
			s.SetCell(x+i, y, vt.Cell{Rune: '─', FG: trackFG, BG: bg, Width: 1})
		}
	}
}
