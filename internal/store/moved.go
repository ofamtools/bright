package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// movedLocked follows an old name. What an agent asks was saved as a question before there
// were decisions, so agents, links and history can still say question:ID.
func (s *Store) movedLocked(ctx context.Context, ref domain.Ref) domain.Ref {
	db, err := s.openDBLocked()
	if err != nil {
		return ref
	}
	return tables{from: db}.moved(ctx, ref)
}

func (t tables) moved(ctx context.Context, ref domain.Ref) domain.Ref {
	if ref.Kind != "question" {
		return ref
	}
	if rec, err := t.get(ctx, ref); err == nil {
		return rec.Ref()
	}
	return ref
}

// eventKinds is the condition for the events of a record, also those from before it moved.
func eventKinds(ref domain.Ref) string {
	if ref.Kind == "decision" {
		return "ref_kind IN ('question', ?)"
	}
	return "ref_kind = ?"
}
