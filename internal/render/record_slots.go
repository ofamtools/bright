package render

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
)

// RecordSlot records one rendered record container's rectangle during the current frame
// (never dot strips) so page-wide overlays can paint over its right edge regardless of
// page or view template.
type RecordSlot struct {
	Record domain.Record
	Rect   Rect
}

// MarkRecord registers a rendered record container for the current frame.
// Callers must not mark dot strips.
func (s *Screen) MarkRecord(rec domain.Record, rect Rect) {
	if s == nil || s.recordingPaused || rec.Ref().IsZero() || rect.W <= 0 || rect.H <= 0 {
		return
	}
	w, h := s.Size()
	if rect.X >= w || rect.Y >= h || rect.X+rect.W <= 0 || rect.Y+rect.H <= 0 {
		return
	}
	s.recordSlots = append(s.recordSlots, RecordSlot{Record: rec, Rect: rect})
}

// CoverRecords takes away what area hides of the containers marked so far. Call it before
// drawing something over them, so that they end where it begins.
func (s *Screen) CoverRecords(area Rect) {
	if s == nil || s.recordingPaused || area.W <= 0 || area.H <= 0 {
		return
	}
	kept := s.recordSlots[:0]
	for _, sl := range s.recordSlots {
		r := sl.Rect
		sameLines := r.Y < area.Y+area.H && area.Y < r.Y+r.H
		if right := r.X + r.W; sameLines && right > area.X && right <= area.X+area.W {
			sl.Rect.W = area.X - r.X
		}
		if sl.Rect.W > 0 {
			kept = append(kept, sl)
		}
	}
	s.recordSlots = kept
}

// RecordSlots returns the record containers marked during the current frame.
func (s *Screen) RecordSlots() []RecordSlot {
	if s == nil {
		return nil
	}
	return s.recordSlots
}

// DrawMarks puts a ✓ on each line of a marked record, in the first blank cell of its left
// gutter (focus bar, then the two cells of the star), or else in its last cell. Draw it after
// all that writes at the right edge.
func (s *Screen) DrawMarks(pal Palette) {
	type line struct {
		ref domain.Ref
		y   int
	}
	done := map[line]bool{}
	sw, sh := s.Size()
	for _, sl := range s.RecordSlots() {
		at := line{ref: sl.Record.Ref(), y: sl.Rect.Y}
		if at.y < 0 || at.y >= sh || done[at] || !sl.Record.BoolProp("marked") {
			continue
		}
		x0, x1 := max(0, sl.Rect.X), min(sw, sl.Rect.X+sl.Rect.W)
		for _, x := range []int{x0, x0 + 1, x0 + 2, x1 - 1} {
			if x < x0 || x >= x1 {
				continue
			}
			cell := s.CellAt(x, at.y)
			if cell.Rune != ' ' && (cell.Rune != 0 || cell.Width == 0) { // a width of 0 is the second half of a wide rune
				continue
			}
			bg := cell.BG
			if bg == vt.ColorDefault {
				bg = pal.Bg
			}
			s.SetCell(x, at.y, vt.Cell{Rune: '✓', FG: pal.Emerald, BG: bg, Attrs: vt.AttrBold, Width: 1})
			done[at] = true
			break
		}
	}
}
