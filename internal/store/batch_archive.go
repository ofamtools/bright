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
// atomically in a single keypress while keeping per-record history intact.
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
		entry := rules[after.Kind].entry(before, after, []string{"archived", "archivedAt"})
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

// undoBatchRecordUpdates restores every un-undone record.updated event carrying batchID
// in one SQLite transaction (newest-first, restoring parents before their children).
func (s *Store) undoBatchRecordUpdates(ctx context.Context, batchID string, events []domain.Event, undoneSeqs map[int64]bool) (string, error) {
	type target struct {
		seq    int64
		before domain.Record
	}
	var targets []target
	for _, ev := range events {
		if undoneSeqs[ev.Seq] || ev.Kind != "record.updated" {
			continue
		}
		if bid, _ := ev.Payload["batchId"].(string); bid != batchID {
			continue
		}
		before, ok := s.takenBack(ctx, ev)
		if !ok {
			continue
		}
		targets = append(targets, target{seq: ev.Seq, before: before})
	}
	if len(targets) == 0 {
		return "", fmt.Errorf("batch %s has no undoable records", batchID)
	}

	now := time.Now().UTC()
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return "", err
	}

	// Preload noun schemas BEFORE opening the write transaction.
	schemas := map[string]domain.NounSchema{}
	for _, tgt := range targets {
		if _, has := schemas[tgt.before.Kind]; !has {
			var sc domain.NounSchema
			if nRec, gerr := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: tgt.before.Kind}); gerr == nil {
				sc = s.nounSchemaLocked(ctx, nRec)
			}
			schemas[tgt.before.Kind] = sc
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}

	var emitted []domain.Event
	for _, tgt := range targets {
		rec := tgt.before
		if rec.CreatedAt.IsZero() {
			rec.CreatedAt = now
		}
		rec.UpdatedAt = now
		rec.Epoch = s.moveEpochLocked(wrote(rec.Ref()))
		raw, err := json.Marshal(rec.Props)
		if err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return "", err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES(?, ?, ?, ?, ?, ?)`,
			rec.Kind, rec.ID, string(raw), rec.CreatedAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), rec.Epoch,
		); err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return "", err
		}
		if err := syncRefRelationsTx(ctx, tx, rec, schemas[rec.Kind], now); err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return "", err
		}
		ev, err := s.appendEventTx(ctx, tx, "record.undone", rec.Ref(), map[string]any{
			"undoneSeq": tgt.seq,
			"restored":  rec.Ref().String(),
			"batchId":   batchID,
		})
		if err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return "", err
		}
		emitted = append(emitted, ev)
	}

	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return "", err
	}
	s.mu.Unlock()

	for _, ev := range emitted {
		s.notify(ev)
	}
	lead := targets[0].before
	if len(targets) == 1 {
		return fmt.Sprintf("reverted update to %s (%s)", lead.Kind, lead.Title()), nil
	}
	return fmt.Sprintf("restored %d %s records (%s + %d sub-items)", len(targets), lead.Kind, lead.Title(), len(targets)-1), nil
}
