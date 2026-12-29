package page

import (
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// InSight is for a page that can say which of its records are on the screen now, so that the
// shell knows what the owner has seen and what may move.
type InSight interface {
	InSight(s Snapshot) []domain.Record
}

// Visit is an optional Snapshot capability: when the owner came to the page that is shown.
type Visit interface{ CameAt() time.Time }

// NewHere is true for a decision that was new when the owner came to the page.
func NewHere(rec domain.Record, s Snapshot) bool {
	if domain.IsNewDecision(rec) {
		return true
	}
	v, ok := s.(Visit)
	if !ok || v.CameAt().IsZero() {
		return false
	}
	return domain.NeedsAnswer(rec) && domain.DecisionSeenAt(rec).After(v.CameAt())
}
