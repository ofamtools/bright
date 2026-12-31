package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Undo walks cleanly backward along the persistent branching undo/redo tree (multi-step, zero
// ping-pong), keeping the undone node as parent.active_child_id so Redo (`ctrl+r`) steps forward.
func (s *Store) Undo(ctx context.Context) (string, error) { return s.undoStep(ctx) }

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

// applyEventDiff applies only the non-LatestOnly reverse (forward=false) or forward (forward=true)
// diff of ev onto the current record (or returns before/after when absent or renamed).
func (s *Store) applyEventDiff(ctx context.Context, ev domain.Event, forward bool) (domain.Record, bool) {
	before, okB := decodeEventRecord(ev.Payload["before"])
	after, okA := decodeEventRecord(ev.Payload["after"])
	base, okBase := before, okB
	if forward {
		base, okBase = after, okA
	}
	if !okB || !okA || before.Ref() != after.Ref() {
		return base, okBase
	}
	now, gone := s.Get(ctx, base.Ref())
	kind := base.Kind
	if gone == nil {
		kind = now.Kind
	}
	var schema domain.NounSchema
	if noun, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = noun.NounSchema()
	}
	changes := slices.DeleteFunc(diffRecords(before, after), func(c domain.FieldChange) bool { return schema.LatestOnly(c.Field) })
	if len(changes) == 0 && before.CreatedAt.Equal(after.CreatedAt) {
		return base, false
	}
	if gone != nil {
		return base, true
	}
	for _, c := range changes {
		val := c.Before
		if forward {
			val = c.After
		}
		if val == nil {
			delete(now.Props, c.Field)
		} else {
			now.Props[c.Field] = val
		}
	}
	if !before.CreatedAt.Equal(after.CreatedAt) {
		now.CreatedAt = base.CreatedAt
	}
	return now, true
}

// isBackgroundNoiseEvent reports whether Mabuchii wrote this by itself: a corrected status, or a
// record that only carries something from one part of Mabuchii to another.
func isBackgroundNoiseEvent(ev domain.Event) bool {
	if ev.Kind == "record.updated" {
		before, okB := decodeEventRecord(ev.Payload["before"])
		after, okA := decodeEventRecord(ev.Payload["after"])
		if okB && okA && before.UpdatedAt.Equal(after.UpdatedAt) {
			return true
		}
	}
	return ev.Ref.Kind == "draft" || ev.Ref.Kind == "step_signal" || ev.Ref.Kind == "message"
}

// writeRestoredRecordTx also says what it touched, for the event of it. So does deleteRecordTx.
func (s *Store) writeRestoredRecordTx(ctx context.Context, tx *sql.Tx, rec domain.Record, dropRef domain.Ref, rels []domain.Relation, schema domain.NounSchema, now time.Time) ([]touch, error) {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	rec.UpdatedAt = now
	raw, err := json.Marshal(rec.Props)
	if err != nil {
		return nil, err
	}
	touches := []touch{replaced(rec.Ref())}
	if !dropRef.IsZero() {
		touches = append(touches, replaced(dropRef))
	}
	for _, rel := range rels {
		touches = append(touches, linked(rel.From))
	}
	rec.Epoch = s.moveEpochLocked(touches...)
	if !dropRef.IsZero() {
		if _, err := tx.ExecContext(ctx, `DELETE FROM records WHERE kind=? AND id=?`, dropRef.Kind, dropRef.ID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES(?,?,?,?,?,?)`,
		rec.Kind, rec.ID, string(raw), rec.CreatedAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), rec.Epoch); err != nil {
		return nil, err
	}
	if !dropRef.IsZero() {
		if _, err := cascadeRelationsTx(ctx, tx, dropRef, rec.Ref()); err != nil {
			return nil, err
		}
	}
	if err := syncRefRelationsTx(ctx, tx, rec, schema, now); err != nil {
		return nil, err
	}
	for _, rel := range rels {
		metaRaw, _ := json.Marshal(rel.Meta)
		if len(metaRaw) == 0 || string(metaRaw) == "null" {
			metaRaw = []byte("{}")
		}
		ts := rel.CreatedAt
		if ts.IsZero() {
			ts = now
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at) VALUES(?,?,?,?,?,?,?)`,
			rel.From.Kind, rel.From.ID, rel.Edge, rel.To.Kind, rel.To.ID, string(metaRaw), ts.UTC().Format(time.RFC3339Nano)); err != nil {
			return nil, err
		}
	}
	return touches, nil
}

func (s *Store) deleteRecordTx(ctx context.Context, tx *sql.Tx, ref domain.Ref) ([]touch, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM records WHERE kind=? AND id=?`, ref.Kind, ref.ID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM relations WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)`, ref.Kind, ref.ID, ref.Kind, ref.ID); err != nil {
		return nil, err
	}
	touches := []touch{replaced(ref)}
	s.moveEpochLocked(touches...)
	return touches, nil
}

func (s *Store) applyUndoRestoreRecord(ctx context.Context, undoneSeq int64, rec domain.Record, rels []domain.Relation) error {
	now := time.Now().UTC()
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	rec.Kind = s.movedLocked(ctx, rec.Ref()).Kind
	var schema domain.NounSchema
	if nRec, err := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: rec.Kind}); err == nil {
		schema = s.nounSchemaLocked(ctx, nRec)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	touches, err := s.writeRestoredRecordTx(ctx, tx, rec, domain.Ref{}, rels, schema, now)
	var ev domain.Event
	if err == nil {
		payload := map[string]any{"undoneSeq": undoneSeq, "restored": rec.Ref().String()}
		logTouches(payload, touches)
		ev, err = s.appendEventTx(withSkipUndoTree(ctx), tx, "record.undone", rec.Ref(), payload)
	}
	if err == nil {
		err = takeOffUndoPathTx(ctx, tx, undoneSeq)
	}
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
