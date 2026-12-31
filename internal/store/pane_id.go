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

const paneIDUsedQuery = `SELECT
	EXISTS(SELECT 1 FROM records WHERE kind='pane' AND id=?1)
	OR EXISTS(SELECT 1 FROM events WHERE ref_kind='pane' AND ref_id=?1)
	OR EXISTS(SELECT 1 FROM relations WHERE from_kind='pane' AND from_id=?1)
	OR EXISTS(SELECT 1 FROM relations WHERE to_kind='pane' AND to_id=?1)`

// paneIDUsed reports whether id names a pane record (archived or not), a deleted
// or renamed pane (from its events), or is referenced by any relation.
func (s *Store) paneIDUsed(ctx context.Context, id string) (bool, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	var used bool
	err = db.QueryRowContext(ctx, paneIDUsedQuery, id).Scan(&used)
	return used, err
}
