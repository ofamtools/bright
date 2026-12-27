package render

import "bright/internal/domain"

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
	if rect.X >= s.width || rect.Y >= s.height || rect.X+rect.W <= 0 || rect.Y+rect.H <= 0 {
		return
	}
	s.recordSlots = append(s.recordSlots, RecordSlot{Record: rec, Rect: rect})
}

// RecordSlots returns the record containers marked during the current frame.
func (s *Screen) RecordSlots() []RecordSlot {
	if s == nil {
		return nil
	}
	return s.recordSlots
}
