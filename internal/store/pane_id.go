package store

import (
	"context"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
)

// NewPaneID returns a pane ID that nothing in the store uses or has used.
func (s *Store) NewPaneID(ctx context.Context) (string, error) {
	for {
		id := domain.NewID("pane")
		used, err := s.paneIDUsed(ctx, id)
		if err != nil {
			return "", fmt.Errorf("new pane ID: %w", err)
		}
		if !used {
			return id, nil
		}
	}
}

// paneIDUsed reports whether id names a pane record (archived or not), a deleted
// or renamed pane (from its events), or is mentioned by any relation or record.
func (s *Store) paneIDUsed(ctx context.Context, id string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return false, err
	}
	var used bool
	err = db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM records WHERE kind='pane' AND id=?1)
		OR EXISTS(SELECT 1 FROM events WHERE ref_kind='pane' AND ref_id=?1)
		OR EXISTS(SELECT 1 FROM relations WHERE from_kind='pane' AND from_id=?1)
		OR EXISTS(SELECT 1 FROM relations WHERE to_kind='pane' AND to_id=?1)
		OR EXISTS(SELECT 1 FROM records WHERE instr(props_json, ?1) > 0)`, id).Scan(&used)
	return used, err
}
