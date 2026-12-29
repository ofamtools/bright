package store

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// SettleTurns marks every unfinished turn that is not the newest of its pane as
// answered, and returns the newest turn of each pane by pane ID. An empty paneID
// means every pane. Turns without a pane are left alone.
func (s *Store) SettleTurns(ctx context.Context, paneID string) (map[string]domain.Record, error) {
	turns, err := s.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true, Filters: map[string]string{"paneId": paneID}})
	if err != nil {
		return nil, err
	}
	newest := domain.NewestTurns(turns)
	for _, tr := range turns {
		last, hasPane := newest[tr.StringProp("paneId")]
		if !hasPane || last.ID == tr.ID || !domain.UnfinishedStatus(tr.StringProp("status")) {
			continue
		}
		if err := s.CorrectStatus(ctx, tr, "status", "answered"); err != nil {
			return newest, err
		}
	}
	return newest, nil
}

// CorrectStatus fixes a stale status property without counting as activity: updatedAt
// stays the same, so recent lists keep their order and Undo steps over the change.
func (s *Store) CorrectStatus(ctx context.Context, rec domain.Record, prop, status string) error {
	_, err := s.Patch(ctx, rec.Ref(), map[string]any{
		prop:        status,
		"updatedAt": rec.UpdatedAt.UTC().Format(time.RFC3339Nano),
	})
	return err
}
