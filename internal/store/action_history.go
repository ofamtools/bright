package store

import (
	"context"

	"bright/internal/actionhistory"
	"bright/internal/domain"
)

func (s *Store) RecordActionHistory(ctx context.Context, entry domain.ActionHistoryEntry) error {
	return actionhistory.Record(ctx, s.execMessage, actionhistory.MaxEntries(ctx, s), entry)
}
func (s *Store) ListActionHistory(ctx context.Context, query string, limit int) ([]domain.ActionHistoryEntry, error) {
	return actionhistory.List(ctx, s.eachRow, query, limit)
}
func (s *Store) GetActionHistory(ctx context.Context, id string) (domain.ActionHistoryEntry, bool, error) {
	return actionhistory.Get(ctx, s.eachRow, id)
}
func (s *Store) ClearActionHistory(ctx context.Context) (int, error) {
	return actionhistory.Clear(ctx, s.execMessage)
}
