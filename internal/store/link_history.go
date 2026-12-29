package store

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// WasUnlinked reports whether a relation between a and b, in either direction, was ever removed.
// Automatic linking asks this first, so a link the user removed does not come back.
func (s *Store) WasUnlinked(ctx context.Context, a, b domain.Ref) (bool, error) {
	return s.hasEvent(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE ref_kind=? AND ref_id=? AND kind='relation.deleted'
			AND json_extract(payload_json,'$.to.kind')=? AND json_extract(payload_json,'$.to.id')=?)
		OR EXISTS(SELECT 1 FROM events WHERE ref_kind=? AND ref_id=? AND kind='relation.deleted'
			AND json_extract(payload_json,'$.to.kind')=? AND json_extract(payload_json,'$.to.id')=?)`,
		a.Kind, a.ID, b.Kind, b.ID, b.Kind, b.ID, a.Kind, a.ID)
}

// EverLinked reports whether a record had a relation of this kind to anything, now or earlier. So a
// record that lost its last one is told from one that never had any.
func (s *Store) EverLinked(ctx context.Context, from domain.Ref, edge string) (bool, error) {
	return s.hasEvent(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE ref_kind=? AND ref_id=? AND kind='relation.created'
			AND json_extract(payload_json,'$.relation.edge')=?)`, from.Kind, from.ID, edge)
}

// WasDeleted reports whether the record was deleted at some time.
func (s *Store) WasDeleted(ctx context.Context, ref domain.Ref) (bool, error) {
	return s.hasEvent(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE ref_kind=? AND ref_id=? AND kind='record.deleted')`, ref.Kind, ref.ID)
}

func (s *Store) hasEvent(ctx context.Context, query string, args ...any) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return false, err
	}
	var found bool
	err = db.QueryRowContext(ctx, query, args...).Scan(&found)
	return found, err
}
