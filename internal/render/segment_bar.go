package render

import "bright/internal/vt"

// Segment is one piece of a segmented progress bar.
type Segment struct {
	Rune rune
	FG   vt.Color
	Attr vt.Attr
}

// SegmentUnit gives one cell width for every segment of a bar, so that the bars of
// all rows line up. maxSegs is the longest bar and width the room for it.
func SegmentUnit(maxSegs, width int) (unitW int, useGap bool) {
	if width <= 0 || maxSegs <= 0 {
		return 0, false
	}
	const maxUnitW = 6
	if maxSegs == 1 {
		return min(maxUnitW, width), false
	}
	if width >= maxSegs*2-1 {
		avail := width - (maxSegs - 1)
		return min(maxUnitW, max(1, avail/maxSegs)), true
	}
	return max(1, min(maxUnitW, width/maxSegs)), false
}

// SegmentsThatFit is how many segments of unitW cells go in width cells.
func SegmentsThatFit(width, unitW int, useGap bool) int {
	if width <= 0 || unitW <= 0 {
		return 0
	}
	if !useGap {
		return width / unitW
	}
	return (width + 1) / (unitW + 1)
}

// DrawSegmentBar draws segs from x, each unitW cells wide, with one blank cell between
// them when useGap is set. It stops at x+width and returns the cell after the last one.
func (s *Screen) DrawSegmentBar(x, y, width, unitW int, useGap bool, segs []Segment, bg vt.Color) int {
	if width <= 0 || len(segs) == 0 {
		return x
	}
	if unitW <= 0 {
		unitW, useGap = SegmentUnit(len(segs), width)
	}
	cx, maxX := x, x+width
	for i, seg := range segs {
		if cx >= maxX {
			break
		}
		segW := min(unitW, maxX-cx)
		for k := range segW {
			s.SetCell(cx+k, y, vt.Cell{Rune: seg.Rune, FG: seg.FG, BG: bg, Attrs: seg.Attr, Width: 1})
		}
		cx += segW
		if useGap && i < len(segs)-1 && cx < maxX {
			s.SetCell(cx, y, vt.Cell{Rune: ' ', BG: bg, Width: 1})
			cx++
		}
	}
	return cx
}
