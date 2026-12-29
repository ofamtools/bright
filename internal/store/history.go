package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	recordHistoryQuery = `SELECT seq, ts, kind, ref_kind, ref_id, payload_json
		 FROM events
		 WHERE ref_kind = ? AND ref_id = ? AND kind IN ('record.created', 'record.updated', 'record.deleted')
		 ORDER BY seq DESC`
	recordHistoryBeforeQuery = `SELECT seq, ts, kind, ref_kind, ref_id, payload_json
		 FROM events
		 WHERE ref_kind = ? AND ref_id = ? AND seq < ? AND kind IN ('record.created', 'record.updated', 'record.deleted')
		 ORDER BY seq DESC
		 LIMIT ?`
	undoneSeqsQuery       = `SELECT payload_json FROM events WHERE kind = 'record.undone'`
	undoneSeqsForRefQuery = `SELECT payload_json FROM events WHERE kind IN ('record.undone', 'record.redone') AND ref_kind = ? AND ref_id = ? ORDER BY seq`
)

// RecordHistory returns newest-first change sets for a single record, including
// per-field diffs and whether each change set has already been undone in the ledger.
func (s *Store) RecordHistory(ctx context.Context, ref domain.Ref, limit int) ([]domain.ChangeSet, error) {
	if ref.IsZero() {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}

	inKinds := func(query string) string { return strings.Replace(query, "ref_kind = ?", eventKinds(ref), 1) }
	batchSize := limit + 20
	var (
		out     []domain.ChangeSet
		lastSeq int64
		first   = true
	)
	for len(out) < limit {
		var rows *sql.Rows
		if first {
			rows, err = db.QueryContext(ctx, inKinds(recordHistoryQuery)+" LIMIT ?", ref.Kind, ref.ID, batchSize)
			first = false
		} else {
			rows, err = db.QueryContext(ctx, inKinds(recordHistoryBeforeQuery), ref.Kind, ref.ID, lastSeq, batchSize)
		}
		if err != nil {
			return nil, err
		}
		scanned := 0
		for rows.Next() {
			scanned++
			var seq int64
			var tsStr, kind, rk, ri, payloadRaw string
			if err := rows.Scan(&seq, &tsStr, &kind, &rk, &ri, &payloadRaw); err != nil {
				rows.Close()
				return nil, err
			}
			lastSeq = seq
			cs, ok := buildChangeSet(seq, tsStr, kind, domain.Ref{Kind: rk, ID: ri}, payloadRaw, false)
			if !ok {
				continue
			}
			out = append(out, cs)
			if len(out) >= limit {
				break
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		if scanned < batchSize {
			break
		}
	}
	if len(out) == 0 {
		return nil, nil
	}

	undoneSeqs, err := loadUndoneSeqsForRefLocked(ctx, db, ref)
	if err != nil {
		return nil, err
	}
	if len(undoneSeqs) > 0 {
		for i := range out {
			out[i].Undone = undoneSeqs[out[i].Seq]
		}
	}
	return out, nil
}

// UndoFieldChange reverts ONLY the specified field from change set seq back to its Before value
// by recording a fresh, undoable record.updated event via Patch/SetProperty.
func (s *Store) UndoFieldChange(ctx context.Context, ref domain.Ref, seq int64, field string) (domain.Record, error) {
	field = strings.TrimSpace(field)
	if ref.IsZero() || field == "" {
		return domain.Record{}, errors.New("ref and field are required")
	}
	cs, err := s.findChangeSet(ctx, ref, seq)
	if err != nil {
		return domain.Record{}, err
	}
	var target *domain.FieldChange
	for i := range cs.Changes {
		if cs.Changes[i].Field == field {
			target = &cs.Changes[i]
			break
		}
	}
	if target == nil {
		return domain.Record{}, fmt.Errorf("field %q not found in change set #%d", field, seq)
	}
	if target.Added || target.Before == nil {
		return s.Patch(ctx, ref, map[string]any{field: nil})
	}
	return s.SetProperty(ctx, ref, field, target.Before)
}

// UndoChangeSet reverts all fields changed in change set seq back to their Before values.
// For record.updated it applies a single new Patch change; for record.created it deletes
// the record; for record.deleted it restores the deleted record if missing or patches its fields.
func (s *Store) UndoChangeSet(ctx context.Context, ref domain.Ref, seq int64) (domain.Record, error) {
	if ref.IsZero() {
		return domain.Record{}, errors.New("ref is required")
	}
	cs, err := s.findChangeSet(ctx, ref, seq)
	if err != nil {
		return domain.Record{}, err
	}
	switch cs.EventKind {
	case "record.created":
		if err := s.Delete(ctx, ref); err != nil {
			return domain.Record{}, err
		}
		return domain.Record{}, nil
	case "record.deleted":
		if _, err := s.Get(ctx, ref); errors.Is(err, ErrNotFound) {
			if err := s.applyUndoRestoreRecord(ctx, seq, cs.Before, nil); err != nil {
				return domain.Record{}, err
			}
			return s.Get(ctx, cs.Before.Ref())
		}
	}
	patch := make(map[string]any, len(cs.Changes))
	for _, fc := range cs.Changes {
		if fc.Added || fc.Before == nil {
			patch[fc.Field] = nil
		} else {
			patch[fc.Field] = fc.Before
		}
	}
	if len(patch) == 0 {
		return s.Get(ctx, ref)
	}
	return s.Patch(ctx, ref, patch)
}

func (s *Store) findChangeSet(ctx context.Context, ref domain.Ref, seq int64) (domain.ChangeSet, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return domain.ChangeSet{}, err
	}
	var tsStr, kind, rk, ri, payloadRaw string
	err = db.QueryRowContext(ctx,
		`SELECT ts, kind, ref_kind, ref_id, payload_json
		 FROM events
		 WHERE seq = ? AND `+eventKinds(ref)+` AND ref_id = ?`,
		seq, ref.Kind, ref.ID,
	).Scan(&tsStr, &kind, &rk, &ri, &payloadRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ChangeSet{}, fmt.Errorf("change set #%d not found for %s: %w", seq, ref, ErrNotFound)
	}
	if err != nil {
		return domain.ChangeSet{}, err
	}
	undoneSeqs, err := loadUndoneSeqsForRefLocked(ctx, db, ref)
	if err != nil {
		return domain.ChangeSet{}, err
	}
	cs, ok := buildChangeSet(seq, tsStr, kind, domain.Ref{Kind: rk, ID: ri}, payloadRaw, undoneSeqs[seq])
	if !ok {
		return domain.ChangeSet{}, fmt.Errorf("event #%d is not a record change set", seq)
	}
	return cs, nil
}

func loadUndoneSeqsForRefLocked(ctx context.Context, db *sql.DB, ref domain.Ref) (map[int64]bool, error) {
	rows, err := db.QueryContext(ctx, strings.Replace(undoneSeqsForRefQuery, "ref_kind = ?", eventKinds(ref), 1), ref.Kind, ref.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	undone := map[int64]bool{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			continue
		}
		if seq, ok := parseUndoneSeq(payload["undoneSeq"]); ok {
			undone[seq] = true
		}
		if seq, ok := parseUndoneSeq(payload["redoneSeq"]); ok {
			delete(undone, seq)
		}
	}
	return undone, rows.Err()
}

func parseUndoneSeq(raw any) (int64, bool) {
	switch v := raw.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	default:
		return 0, false
	}
}

func buildChangeSet(seq int64, tsStr, kind string, ref domain.Ref, payloadRaw string, undone bool) (domain.ChangeSet, bool) {
	ts, _ := time.Parse(time.RFC3339Nano, tsStr)
	payload := map[string]any{}
	_ = json.Unmarshal([]byte(payloadRaw), &payload)

	cs := domain.ChangeSet{
		Seq:       seq,
		Timestamp: ts,
		EventKind: kind,
		Ref:       ref,
		Undone:    undone,
	}

	switch kind {
	case "record.updated":
		before, okB := decodeEventRecord(payload["before"])
		after, okA := decodeEventRecord(payload["after"])
		if !okB || !okA {
			return domain.ChangeSet{}, false
		}
		cs.Before = before
		cs.After = after
		cs.Changes = diffRecords(before, after)
		if len(cs.Changes) == 0 {
			return domain.ChangeSet{}, false
		}
		cs.Summary = changeSetSummary(kind, ref, cs.Changes)
		return cs, true

	case "record.created":
		after, okA := decodeEventRecord(payload["after"])
		if !okA {
			return domain.ChangeSet{}, false
		}
		cs.After = after
		keys := sortedMapKeys(after.Props)
		for _, k := range keys {
			v := after.Props[k]
			if isEmptyPropValue(v) {
				continue
			}
			cs.Changes = append(cs.Changes, domain.FieldChange{
				Field:  k,
				Before: nil,
				After:  v,
				Added:  true,
			})
		}
		cs.Summary = changeSetSummary(kind, ref, cs.Changes)
		return cs, true

	case "record.deleted":
		before, okB := decodeEventRecord(payload["before"])
		if !okB {
			return domain.ChangeSet{}, false
		}
		cs.Before = before
		keys := sortedMapKeys(before.Props)
		for _, k := range keys {
			v := before.Props[k]
			if isEmptyPropValue(v) {
				continue
			}
			cs.Changes = append(cs.Changes, domain.FieldChange{
				Field:   k,
				Before:  v,
				After:   nil,
				Removed: true,
			})
		}
		cs.Summary = changeSetSummary(kind, ref, cs.Changes)
		return cs, true

	default:
		return domain.ChangeSet{}, false
	}
}

func diffRecords(before, after domain.Record) []domain.FieldChange {
	keySet := make(map[string]struct{}, len(before.Props)+len(after.Props)+2)
	for k := range before.Props {
		keySet[k] = struct{}{}
	}
	for k := range after.Props {
		keySet[k] = struct{}{}
	}
	if before.ID != after.ID {
		keySet["id"] = struct{}{}
	}
	if before.Kind != after.Kind {
		keySet["kind"] = struct{}{}
	}

	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var changes []domain.FieldChange
	for _, k := range keys {
		var bVal, aVal any
		var inB, inA bool
		switch k {
		case "id":
			bVal, inB = before.ID, before.ID != ""
			aVal, inA = after.ID, after.ID != ""
		case "kind":
			bVal, inB = before.Kind, before.Kind != ""
			aVal, inA = after.Kind, after.Kind != ""
		default:
			bVal, inB = before.Props[k]
			if inB && bVal == nil {
				inB = false
			}
			aVal, inA = after.Props[k]
			if inA && aVal == nil {
				inA = false
			}
		}
		if !inB && !inA {
			continue
		}
		if inB && inA && canonicalEqual(bVal, aVal) {
			continue
		}
		changes = append(changes, domain.FieldChange{
			Field:   k,
			Before:  bVal,
			After:   aVal,
			Added:   !inB && inA,
			Removed: inB && !inA,
		})
	}
	return changes
}

func canonicalEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	ba, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	if errA == nil && errB == nil {
		return bytes.Equal(ba, bb)
	}
	return reflect.DeepEqual(a, b)
}

func isEmptyPropValue(v any) bool {
	if v == nil {
		return true
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	case []string:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	default:
		return false
	}
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func changeSetSummary(kind string, ref domain.Ref, changes []domain.FieldChange) string {
	fields := make([]string, 0, len(changes))
	for _, c := range changes {
		fields = append(fields, c.Field)
	}
	switch kind {
	case "record.created":
		return fmt.Sprintf("Created %s (%d fields)", ref.Kind, len(changes))
	case "record.deleted":
		return fmt.Sprintf("Deleted %s (%d fields)", ref.Kind, len(changes))
	default:
		if len(fields) == 0 {
			return "Updated " + ref.Kind
		}
		if len(fields) > 4 {
			return fmt.Sprintf("Updated %s +%d more", strings.Join(fields[:4], ", "), len(fields)-4)
		}
		return "Updated " + strings.Join(fields, ", ")
	}
}
