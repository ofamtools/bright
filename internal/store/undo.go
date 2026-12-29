package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Undo walks cleanly backward through the event ledger (multi-step, zero ping-pong).
// Each undone event is marked consumed via a `record.undone` ledger entry so pressing `u`
// repeatedly steps further back in history rather than toggling the same mutation.
// It steps over what Bright wrote by itself (see isBackgroundNoiseEvent) and over changes of
// properties of which only the latest value counts.
func (s *Store) Undo(ctx context.Context) (string, error) {
	events, err := s.Events(ctx, 250)
	if err != nil {
		return "", err
	}
	undoneSeqs := map[int64]bool{}
	for _, ev := range events {
		if ev.Kind == "record.undone" {
			if raw, ok := ev.Payload["undoneSeq"]; ok {
				switch v := raw.(type) {
				case float64:
					undoneSeqs[int64(v)] = true
				case int64:
					undoneSeqs[v] = true
				case int:
					undoneSeqs[int64(v)] = true
				}
			}
		}
	}

	for _, ev := range events {
		if undoneSeqs[ev.Seq] || IsAutomatic(ev) || isBackgroundNoiseEvent(ev) {
			continue
		}
		switch ev.Kind {
		case "record.updated":
			rec, ok := s.takenBack(ctx, ev)
			if !ok {
				continue
			}
			if batchID, _ := ev.Payload["batchId"].(string); batchID != "" {
				return s.undoBatchRecordUpdates(ctx, batchID, events, undoneSeqs)
			}
			if err := s.applyUndoRestoreRecord(ctx, ev.Seq, rec, nil); err != nil {
				return "", err
			}
			return fmt.Sprintf("reverted update to %s (%s)", rec.Kind, rec.Title()), nil

		case "record.deleted":
			before, ok := decodeEventRecord(ev.Payload["before"])
			if !ok {
				continue
			}
			var rels []domain.Relation
			if rawRels, ok := ev.Payload["relations"]; ok {
				if b, err := json.Marshal(rawRels); err == nil {
					_ = json.Unmarshal(b, &rels)
				}
			}
			if err := s.applyUndoRestoreRecord(ctx, ev.Seq, before, rels); err != nil {
				return "", err
			}
			return fmt.Sprintf("restored %s (%s)", before.Kind, before.Title()), nil

		case "record.created":
			if err := s.applyUndoDeleteRecord(ctx, ev.Seq, ev.Ref); err != nil {
				return "", err
			}
			return fmt.Sprintf("undid creation of %s", ev.Ref), nil
		}
	}
	return "", errors.New("nothing to undo")
}

func decodeEventRecord(raw any) (domain.Record, bool) {
	if raw == nil {
		return domain.Record{}, false
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return domain.Record{}, false
	}
	var rec domain.Record
	if err := json.Unmarshal(b, &rec); err != nil || rec.Kind == "" || rec.ID == "" {
		return domain.Record{}, false
	}
	if rec.Props == nil {
		rec.Props = map[string]any{}
	}
	return rec, true
}

// takenBack is the record of an update as it is now, with only what the update changed put
// back. ok is false when there is nothing to put back.
func (s *Store) takenBack(ctx context.Context, ev domain.Event) (rec domain.Record, ok bool) {
	before, okB := decodeEventRecord(ev.Payload["before"])
	after, okA := decodeEventRecord(ev.Payload["after"])
	if !okB || !okA {
		return before, okB
	}
	if before.Ref() != after.Ref() {
		return before, true
	}
	now, gone := s.Get(ctx, before.Ref())
	kind := before.Kind
	if gone == nil {
		kind = now.Kind // it may have moved since
	}
	var schema domain.NounSchema
	if noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = noun.NounSchema()
	}
	changes := slices.DeleteFunc(diffRecords(before, after), func(c domain.FieldChange) bool { return schema.LatestOnly(c.Field) })
	if len(changes) == 0 && before.CreatedAt.Equal(after.CreatedAt) {
		return before, false
	}
	if gone != nil {
		return before, true // it is gone: put back what the history has
	}
	for _, c := range changes {
		if c.Before == nil {
			delete(now.Props, c.Field)
		} else {
			now.Props[c.Field] = c.Before
		}
	}
	if !before.CreatedAt.Equal(after.CreatedAt) {
		now.CreatedAt = before.CreatedAt
	}
	return now, true
}

// isBackgroundNoiseEvent reports whether Bright wrote this by itself: a corrected status, or a
// record that only carries something from one part of Bright to another.
func isBackgroundNoiseEvent(ev domain.Event) bool {
	if ev.Kind == "record.updated" {
		before, okB := decodeEventRecord(ev.Payload["before"])
		after, okA := decodeEventRecord(ev.Payload["after"])
		// Only a correction (CorrectStatus) keeps updatedAt.
		if okB && okA && before.UpdatedAt.Equal(after.UpdatedAt) {
			return true
		}
	}
	switch ev.Ref.Kind {
	case "draft", "step_signal", "message":
		return true
	}
	return false
}

func (s *Store) applyUndoRestoreRecord(ctx context.Context, undoneSeq int64, rec domain.Record, rels []domain.Relation) error {
	now := time.Now().UTC()
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	raw, err := json.Marshal(rec.Props)
	if err != nil {
		return err
	}

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	rec.Kind = s.movedLocked(ctx, rec.Ref()).Kind
	touches := []touch{replaced(rec.Ref())}
	for _, rel := range rels {
		touches = append(touches, linked(rel.From))
	}
	rec.Epoch = s.moveEpochLocked(touches...)
	var schema domain.NounSchema
	if nRec, err := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: rec.Kind}); err == nil {
		schema = s.nounSchemaLocked(ctx, nRec)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES(?, ?, ?, ?, ?, ?)`,
		rec.Kind, rec.ID, string(raw), rec.CreatedAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), rec.Epoch,
	)
	if err == nil {
		err = syncRefRelationsTx(ctx, tx, rec, schema, now)
	}
	if err == nil && len(rels) > 0 {
		for _, rel := range rels {
			metaRaw, _ := json.Marshal(rel.Meta)
			if len(metaRaw) == 0 || string(metaRaw) == "null" {
				metaRaw = []byte("{}")
			}
			ts := rel.CreatedAt
			if ts.IsZero() {
				ts = now
			}
			if _, err = tx.ExecContext(ctx,
				`INSERT OR REPLACE INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
				rel.From.Kind, rel.From.ID, rel.Edge, rel.To.Kind, rel.To.ID, string(metaRaw), ts.UTC().Format(time.RFC3339Nano),
			); err != nil {
				break
			}
		}
	}
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	ev, err := s.appendEventTx(ctx, tx, "record.undone", rec.Ref(), map[string]any{
		"undoneSeq": undoneSeq,
		"restored":  rec.Ref().String(),
	})
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.notify(ev)
	return nil
}

func (s *Store) applyUndoDeleteRecord(ctx context.Context, undoneSeq int64, ref domain.Ref) error {
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	ref = s.movedLocked(ctx, ref)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM records WHERE kind=? AND id=?`, ref.Kind, ref.ID); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM relations WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)`,
		ref.Kind, ref.ID, ref.Kind, ref.ID,
	); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	s.moveEpochLocked(replaced(ref))
	ev, err := s.appendEventTx(ctx, tx, "record.undone", ref, map[string]any{
		"undoneSeq": undoneSeq,
		"removed":   ref.String(),
	})
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.notify(ev)
	return nil
}
