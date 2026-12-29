package store

import (
	"context"
	"errors"
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// EmitEvent appends a named lifecycle or hook event to the store's audit ledger
// and notifies in-process subscribers.
func (s *Store) EmitEvent(ctx context.Context, kind string, ref domain.Ref, payload map[string]any) (domain.Event, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return domain.Event{}, errors.New("event kind is required")
	}
	copyPayload := map[string]any{}
	maps.Copy(copyPayload, payload)

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return domain.Event{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return domain.Event{}, err
	}
	ev, err := s.appendEventTx(ctx, tx, kind, ref, copyPayload)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Event{}, err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return domain.Event{}, err
	}
	s.mu.Unlock()

	s.notify(ev)
	return ev, nil
}
