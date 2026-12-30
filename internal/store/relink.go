package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// ErrAlreadyExists is returned when a target record Ref already exists.
var ErrAlreadyExists = errors.New("record already exists")

// RelinkResult summarizes an atomic record rename/kind-change and its cascaded updates.
type RelinkResult struct {
	OldRef           domain.Ref    `json:"oldRef"`
	NewRef           domain.Ref    `json:"newRef"`
	RelationsUpdated int           `json:"relationsUpdated"`
	RecordsUpdated   int           `json:"recordsUpdated"`
	Record           domain.Record `json:"record"`
	EventSeq         int64         `json:"eventSeq,omitempty"`
}

var relinkSingleRefTargets = map[string]string{
	"projectId":           "project",
	"themeId":             "theme",
	"taskId":              "task",
	"paneId":              "pane",
	"activePaneId":        "pane",
	"orchestratorPaneId":  "pane",
	"laneId":              "lane",
	"pipelineId":          "pipeline",
	"defaultPipelineId":   "pipeline",
	"runId":               "run",
	"lastRunId":           "run",
	"turnId":              "turn",
	"harness":             "harness",
	"profileId":           "profile",
	"documentId":          "document",
	"todayChecklistDocId": "document",
	"prId":                "pr",
	"questionId":          "question",
	"decisionId":          "decision",
	"scheduleId":          "schedule",
	"pomodoroId":          "pomodoro",
	"repoId":              "repo",
	"worktreeId":          "worktree",
}

var relinkListRefTargets = map[string]string{
	"taskIds":     "task",
	"tasks":       "task",
	"projectIds":  "project",
	"projects":    "project",
	"paneIds":     "pane",
	"panes":       "pane",
	"laneIds":     "lane",
	"lanes":       "lane",
	"worktreeIds": "worktree",
	"pipelineIds": "pipeline",
	"runIds":      "run",
	"documentIds": "document",
	"repoIds":     "repo",
}

// Relink atomically renames a record's ID and/or changes its noun kind from oldRef to newRef,
// cascading updates across all relations and all referencing record properties in a single
// SQLite transaction, and recording an audited ChangeSet event.
func (s *Store) Relink(ctx context.Context, oldRef, newRef domain.Ref) (RelinkResult, error) {
	oldRef.Kind = strings.TrimSpace(oldRef.Kind)
	oldRef.ID = strings.TrimSpace(oldRef.ID)
	newRef.Kind = strings.TrimSpace(newRef.Kind)
	newRef.ID = strings.TrimSpace(newRef.ID)
	if oldRef.IsZero() {
		return RelinkResult{}, errors.New("oldRef kind and id are required")
	}
	if newRef.Kind == "" {
		newRef.Kind = oldRef.Kind
	}
	if newRef.IsZero() {
		return RelinkResult{}, errors.New("newRef kind and id are required")
	}
	if err := refuseSideNouns(oldRef.Kind, newRef.Kind); err != nil {
		return RelinkResult{}, err
	}

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return RelinkResult{}, err
	}

	before, err := s.getLocked(ctx, oldRef)
	if err != nil {
		s.mu.Unlock()
		return RelinkResult{}, err
	}
	if oldRef == newRef {
		s.mu.Unlock()
		return RelinkResult{
			OldRef: oldRef,
			NewRef: newRef,
			Record: before.Clone(),
		}, nil
	}
	if _, err := s.getLocked(ctx, newRef); err == nil {
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("%w: %s", ErrAlreadyExists, newRef)
	} else if !errors.Is(err, ErrNotFound) {
		s.mu.Unlock()
		return RelinkResult{}, err
	}

	schemaByKind, err := s.loadNounSchemasLocked(ctx, db)
	if err != nil {
		s.mu.Unlock()
		return RelinkResult{}, err
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	after := before.Clone()
	after.Kind = newRef.Kind
	after.ID = newRef.ID
	after.UpdatedAt = now
	touches := []touch{replaced(oldRef), replaced(newRef)}
	after.Epoch = s.moveEpochLocked(touches...)
	if rewrittenSelf, changed := rewritePropsForRelink(after, schemaByKind[after.Kind], oldRef, newRef); changed {
		after.Props = rewrittenSelf
	}
	afterRaw, err := json.Marshal(after.Props)
	if err != nil {
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("marshal moved record props: %w", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return RelinkResult{}, err
	}

	// 1. Move/update the target record preserving created_at and props.
	if _, err := tx.ExecContext(ctx,
		`UPDATE records SET kind=?, id=?, props_json=?, created_at=?, updated_at=?, epoch=? WHERE kind=? AND id=?`,
		after.Kind, after.ID, string(afterRaw), after.CreatedAt.Format(time.RFC3339Nano), nowStr, after.Epoch,
		oldRef.Kind, oldRef.ID,
	); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("update record %s -> %s: %w", oldRef, newRef, err)
	}

	// 2. Cascade across relations table (both outgoing and incoming edges, handling self-loops safely).
	relationsUpdated, err := cascadeRelationsTx(ctx, tx, oldRef, newRef)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("cascade relations %s -> %s: %w", oldRef, newRef, err)
	}

	// 3. Cascade across props_json of every other record.
	others, err := loadOtherRecordsTx(ctx, tx, newRef)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("scan records for relink: %w", err)
	}

	recordsUpdated := 0
	for _, rec := range others {
		updatedProps, changed := rewritePropsForRelink(rec, schemaByKind[rec.Kind], oldRef, newRef)
		if !changed {
			continue
		}
		raw, merr := json.Marshal(updatedProps)
		if merr != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return RelinkResult{}, fmt.Errorf("marshal cascaded props for %s: %w", rec.Ref(), merr)
		}
		touches = append(touches, wrote(rec.Ref()))
		ep := s.moveEpochLocked(wrote(rec.Ref()))
		if _, uerr := tx.ExecContext(ctx,
			`UPDATE records SET props_json=?, updated_at=?, epoch=? WHERE kind=? AND id=?`,
			string(raw), nowStr, ep, rec.Kind, rec.ID,
		); uerr != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return RelinkResult{}, fmt.Errorf("update cascaded record %s: %w", rec.Ref(), uerr)
		}
		rec.Props = updatedProps
		rec.UpdatedAt = now
		rec.Epoch = ep
		if serr := syncRefRelationsTx(ctx, tx, rec, schemaByKind[rec.Kind], now); serr != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return RelinkResult{}, fmt.Errorf("sync ref relations for %s: %w", rec.Ref(), serr)
		}
		recordsUpdated++
	}

	// Keep auto-synced outgoing ref relations on the moved record consistent with its schema.
	if err := syncRefRelationsTx(ctx, tx, after, schemaByKind[after.Kind], now); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("sync moved record ref relations: %w", err)
	}

	// 4. Record an audited ChangeSet event in the ledger.
	payload := map[string]any{
		"before":           before,
		"after":            after,
		"relink":           true,
		"oldRef":           oldRef.String(),
		"newRef":           newRef.String(),
		"relationsUpdated": relationsUpdated,
		"recordsUpdated":   recordsUpdated,
	}
	logTouches(payload, touches)
	ev, err := s.appendEventTx(ctx, tx, "record.updated", newRef, payload)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return RelinkResult{}, fmt.Errorf("append relink audit event: %w", err)
	}

	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return RelinkResult{}, err
	}
	s.mu.Unlock()

	s.notify(ev)
	return RelinkResult{
		OldRef:           oldRef,
		NewRef:           newRef,
		RelationsUpdated: relationsUpdated,
		RecordsUpdated:   recordsUpdated,
		Record:           after.Clone(),
		EventSeq:         ev.Seq,
	}, nil
}

func (s *Store) loadNounSchemasLocked(ctx context.Context, db *sql.DB) (map[string]domain.NounSchema, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, props_json, created_at, updated_at, epoch FROM records WHERE kind = 'noun'`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nouns []domain.Record
	for rows.Next() {
		var id, raw, createdStr, updatedStr string
		var ep int64
		if err := rows.Scan(&id, &raw, &createdStr, &updatedStr, &ep); err != nil {
			return nil, err
		}
		rec, err := decodeRecord("noun", id, raw, createdStr, updatedStr, ep)
		if err != nil {
			return nil, err
		}
		nouns = append(nouns, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	schemas := make(map[string]domain.NounSchema, len(nouns))
	for _, noun := range nouns {
		schemas[noun.ID] = s.nounSchemaLocked(ctx, noun)
	}
	return schemas, nil
}

type relinkRelationRow struct {
	fromKind  string
	fromID    string
	edge      string
	toKind    string
	toID      string
	metaJSON  string
	createdAt string
}

func cascadeRelationsTx(ctx context.Context, tx *sql.Tx, oldRef, newRef domain.Ref) (int, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT from_kind, from_id, edge, to_kind, to_id, meta_json, created_at
		 FROM relations
		 WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)`,
		oldRef.Kind, oldRef.ID, oldRef.Kind, oldRef.ID,
	)
	if err != nil {
		return 0, err
	}
	var matched []relinkRelationRow
	for rows.Next() {
		var r relinkRelationRow
		if err := rows.Scan(&r.fromKind, &r.fromID, &r.edge, &r.toKind, &r.toID, &r.metaJSON, &r.createdAt); err != nil {
			rows.Close()
			return 0, err
		}
		matched = append(matched, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	if len(matched) == 0 {
		return 0, nil
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM relations WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)`,
		oldRef.Kind, oldRef.ID, oldRef.Kind, oldRef.ID,
	); err != nil {
		return 0, err
	}

	for _, r := range matched {
		if r.fromKind == oldRef.Kind && r.fromID == oldRef.ID {
			r.fromKind = newRef.Kind
			r.fromID = newRef.ID
		}
		if r.toKind == oldRef.Kind && r.toID == oldRef.ID {
			r.toKind = newRef.Kind
			r.toID = newRef.ID
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at)
			 VALUES(?, ?, ?, ?, ?, ?, ?)`,
			r.fromKind, r.fromID, r.edge, r.toKind, r.toID, r.metaJSON, r.createdAt,
		); err != nil {
			return 0, err
		}
	}
	return len(matched), nil
}

func loadOtherRecordsTx(ctx context.Context, tx *sql.Tx, exclude domain.Ref) ([]domain.Record, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT kind, id, props_json, created_at, updated_at, epoch
		 FROM records
		 WHERE NOT (kind=? AND id=?)`,
		exclude.Kind, exclude.ID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Record
	for rows.Next() {
		var kind, id, raw, createdStr, updatedStr string
		var ep int64
		if err := rows.Scan(&kind, &id, &raw, &createdStr, &updatedStr, &ep); err != nil {
			return nil, err
		}
		rec, err := decodeRecord(kind, id, raw, createdStr, updatedStr, ep)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func rewritePropsForRelink(rec domain.Record, schema domain.NounSchema, oldRef, newRef domain.Ref) (map[string]any, bool) {
	if len(rec.Props) == 0 {
		return nil, false
	}
	oldQualified := oldRef.String()
	newQualified := newRef.String()

	var updated map[string]any
	ensureCopy := func() {
		if updated == nil {
			updated = make(map[string]any, len(rec.Props))
			maps.Copy(updated, rec.Props)
		}
	}

	// Paired targetKind + targetId properties (e.g. polymorphic links/rules).
	if tk, ok := rec.Props["targetKind"].(string); ok && strings.TrimSpace(tk) == oldRef.Kind {
		if tid, ok := rec.Props["targetId"].(string); ok && strings.TrimSpace(tid) == oldRef.ID {
			ensureCopy()
			updated["targetKind"] = newRef.Kind
			updated["targetId"] = newRef.ID
		}
	}

	for key, val := range rec.Props {
		if val == nil {
			continue
		}
		// 1. Qualified ref match ("oldKind:oldID" -> "newKind:newID") works unambiguously on any prop.
		if next, changed := rewriteRefValue(val, oldQualified, newQualified, false); changed {
			ensureCopy()
			updated[key] = next
			continue
		}
		// 2. Typed ref property matching oldRef.Kind (schema-declared, standard, or <kind>Id/<kind>Ids).
		targetKind, isList := relinkPropTargetKind(rec.Kind, schema, key)
		if targetKind == oldRef.Kind {
			if next, changed := rewriteRefValue(val, oldRef.ID, newRef.ID, isList); changed {
				ensureCopy()
				updated[key] = next
			}
		}
	}

	if updated == nil {
		return nil, false
	}
	return updated, true
}

func relinkPropTargetKind(ownerKind string, schema domain.NounSchema, prop string) (targetKind string, isList bool) {
	if ps, ok := schema.PropertySpec(prop); ok && ps.Type == domain.PropRef {
		if tk := strings.TrimSpace(ps.TargetKind); tk != "" {
			return tk, strings.HasSuffix(prop, "Ids")
		}
		if prop == "parentId" || prop == schema.ParentProp {
			return ownerKind, false
		}
	}
	if prop == "parentId" || (schema.ParentProp != "" && prop == schema.ParentProp) {
		return ownerKind, false
	}
	if tk, ok := relinkSingleRefTargets[prop]; ok {
		return tk, false
	}
	if tk, ok := relinkListRefTargets[prop]; ok {
		return tk, true
	}
	if strings.HasSuffix(prop, "Ids") && len(prop) > 3 {
		prefix := strings.ToLower(strings.TrimSuffix(prop, "Ids"))
		return prefix, true
	}
	if strings.HasSuffix(prop, "Id") && len(prop) > 2 {
		prefix := strings.ToLower(strings.TrimSuffix(prop, "Id"))
		return prefix, false
	}
	return "", false
}

func rewriteRefValue(val any, oldVal, newVal string, allowCSV bool) (any, bool) {
	switch v := val.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == oldVal {
			return newVal, true
		}
		if allowCSV && strings.Contains(v, ",") {
			parts := strings.Split(v, ",")
			changed := false
			for i, p := range parts {
				if strings.TrimSpace(p) == oldVal {
					parts[i] = newVal
					changed = true
				}
			}
			if changed {
				return strings.Join(parts, ","), true
			}
		}
		return val, false

	case []string:
		changed := false
		out := make([]string, len(v))
		for i, item := range v {
			if strings.TrimSpace(item) == oldVal {
				out[i] = newVal
				changed = true
			} else {
				out[i] = item
			}
		}
		if !changed {
			return val, false
		}
		return out, true

	case []any:
		changed := false
		out := make([]any, len(v))
		for i, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) == oldVal {
				out[i] = newVal
				changed = true
			} else {
				out[i] = item
			}
		}
		if !changed {
			return val, false
		}
		return out, true

	default:
		return val, false
	}
}
