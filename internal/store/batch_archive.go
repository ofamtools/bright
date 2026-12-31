package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ArchiveBatch soft-archives all refs in the exact caller-supplied order (e.g. bottom-up
// post-order from leaves to parent) inside one SQLite transaction. Every emitted
// record.updated event carries a shared batchId so Store.Undo reverts the entire batch
// atomically in a single keypress while keeping per-record history intact. A marked record
// loses its mark in the same transaction.
func (s *Store) ArchiveBatch(ctx context.Context, refs []domain.Ref) ([]domain.Record, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	for _, ref := range refs {
		if err := refuseSideNouns(ref.Kind); err != nil {
			return nil, err
		}
	}
	now := time.Now().UTC()
	archivedAt := now.Format(time.RFC3339)

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}

	// Read all target records BEFORE opening the SQLite write transaction
	// (SQLite uses a single connection; calling db.QueryRow while tx is open deadlocks).
	seen := make(map[domain.Ref]bool, len(refs))
	var befores []domain.Record
	rules := map[string]historyRule{}
	for _, ref := range refs {
		if ref.IsZero() || seen[ref] {
			continue
		}
		seen[ref] = true
		before, err := s.getLocked(ctx, ref)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		if before.BoolProp("archived") {
			continue
		}
		befores = append(befores, before)
		if _, known := rules[before.Kind]; !known {
			rules[before.Kind] = s.historyRuleLocked(ctx, before.Kind)
		}
	}
	if len(befores) == 0 {
		s.mu.Unlock()
		return nil, nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}

	batchID := fmt.Sprintf("batch-%d-%d", now.UnixNano(), s.moveEpochLocked())
	archived := make([]domain.Record, 0, len(befores))
	events := make([]domain.Event, 0, len(befores))

	for _, before := range befores {
		after := before.Clone()
		after.UpdatedAt = now
		after.Epoch = s.moveEpochLocked(wrote(after.Ref()))
		after.Props["archived"] = true
		after.Props["archivedAt"] = archivedAt
		changed := []string{"archived", "archivedAt"}
		if before.BoolProp("marked") { // what is archived is no longer picked; undo picks it again
			after.Props["marked"] = false
			changed = append(changed, "marked")
		}

		raw, err := json.Marshal(after.Props)
		if err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE records SET props_json=?, updated_at=?, epoch=? WHERE kind=? AND id=?`,
			string(raw), now.Format(time.RFC3339Nano), after.Epoch, after.Kind, after.ID,
		); err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return nil, err
		}
		entry := rules[after.Kind].entry(before, after, changed)
		if entry != nil {
			entry["batchId"] = batchID
		}
		ev, err := s.logUpdateTx(ctx, tx, before, after, entry)
		if err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return nil, err
		}
		archived = append(archived, after.Clone())
		events = append(events, ev)
	}

	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.mu.Unlock()

	for _, ev := range events {
		s.notify(ev)
	}
	return archived, nil
}
