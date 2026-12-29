package render

import "ofam.dev/mabuchii/internal/domain"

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
