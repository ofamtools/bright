package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// Two of the side tables are few rows that are rarely written, so their rows are records:
// telemetry_bench_test.go has the numbers. They leave no step in the history.
const (
	historyRunKind = "history_run"
	summaryAskKind = "summary_ask"
)

const telemetryActor = "telemetry"

// retention says how many records of a kind stay. The oldest go when a new one is written.
type retention struct {
	kind  string
	keep  int
	spare string // a record where this is true always stays, and is not counted
}

func telemetryRetention() []retention {
	return []retention{{kind: historyRunKind, keep: 100, spare: "removes"}} // the runs that removed are added up
}

func (r retention) of(kind string) bool { return r.kind == kind }

func (r retention) prune(ctx context.Context, tx *sql.Tx) ([]string, error) {
	return returnedIDs(ctx, tx, `DELETE FROM records WHERE kind=?1 AND id IN (SELECT id FROM records
		WHERE kind=?1 AND NOT COALESCE(json_extract(props_json, ?2), 0) ORDER BY CAST(id AS INTEGER) DESC LIMIT -1 OFFSET ?3) RETURNING id`,
		r.kind, jsonPathForField(r.spare), r.keep)
}

// foldTelemetry makes records of the rows that are still in the two tables. The tables stay,
// empty: an older Mabuchii that still runs writes into them, and the next start takes that over.
func foldTelemetry(db *sql.DB) error {
	return errors.Join(
		foldTable(db, historyRunKind, "history_runs", `SELECT ?1, CAST((SELECT COALESCE(MAX(CAST(id AS INTEGER)),0) FROM records WHERE kind=?1) + ROW_NUMBER() OVER (ORDER BY t.id) AS TEXT), json_object('actor',?2,'title',rule,'rule',rule,'removes',json(iif(removes,'true','false')),
			'startedAt',started_at,'endedAt',ended_at,'doneTo',done_to,'entries',entries,'bytes',bytes,'found',json(nullif(found_json,''))), started_at, started_at FROM history_runs t`),
		foldTable(db, summaryAskKind, "summary_asks", `SELECT ?1, turn_id, json_object('actor',?2,'title',turn_id,'turnId',turn_id,'by',asked_by,'paneId',pane_id,'askedAt',asked_at), asked_at, asked_at FROM summary_asks t`),
	)
}

func foldTable(db *sql.DB, kind, table, rows string) error {
	var left bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM ` + table + `)`).Scan(&left); err != nil || !left {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// The first statement writes, so no other process adds a row before the second one.
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{`INSERT OR IGNORE INTO records(kind, id, props_json, created_at, updated_at) ` + rows, []any{kind, telemetryActor}},
		{`DELETE FROM ` + table, nil},
		{`INSERT OR REPLACE INTO record_signals(ref_kind, ref_id) VALUES(?, ?)`, []any{anyRecord.Kind, anyRecord.ID}},
	} {
		if _, err := tx.Exec(step.sql, step.args...); err != nil {
			return fmt.Errorf("make records of %s: %w", table, err)
		}
	}
	return tx.Commit()
}

// telemetryTx runs a statement that returns the IDs of the records it changed, removes what the
// retention no longer keeps, and tells windows and other processes. Without a change it tells
// nobody. Call it while mu is held for writing, and commit with commitLocked.
func (s *Store) telemetryTx(ctx context.Context, tx *sql.Tx, kind, query string, args ...any) ([]string, error) {
	ids, err := returnedIDs(ctx, tx, query, args...)
	if err != nil || len(ids) == 0 {
		return ids, err
	}
	changed := slices.Clone(ids)
	for _, r := range telemetryRetention() {
		if r.of(kind) {
			gone, err := r.prune(ctx, tx)
			if err != nil {
				return nil, err
			}
			changed = append(changed, gone...)
		}
	}
	touches := make([]touch, len(changed))
	for i, id := range changed {
		touches[i] = wrote(domain.Ref{Kind: kind, ID: id})
	}
	epoch := s.moveEpochLocked(touches...)
	for _, t := range touches {
		if _, err := tx.ExecContext(ctx, `UPDATE records SET epoch=? WHERE kind=? AND id=?`, epoch, kind, t.on().ID); err != nil {
			return nil, err
		}
		if err := s.signalTx(ctx, tx, t.on()); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func (s *Store) writeTelemetry(ctx context.Context, kind, query string, args ...any) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	ids, err := s.telemetryTx(ctx, tx, kind, query, args...)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return ids, s.commitLocked(tx)
}

// addTelemetry writes a new record and returns its ID, the next number of its kind.
func (s *Store) addTelemetry(ctx context.Context, kind string, at time.Time, props map[string]any) (string, error) {
	props["actor"] = telemetryActor
	raw, err := json.Marshal(props)
	if err != nil {
		return "", err
	}
	ids, err := s.writeTelemetry(ctx, kind, `INSERT INTO records(kind, id, props_json, created_at, updated_at)
		SELECT ?1, CAST(COALESCE(MAX(CAST(id AS INTEGER)),0)+1 AS TEXT), ?2, ?3, ?3 FROM records WHERE kind=?1 RETURNING id`, kind, string(raw), at.UTC().Format(checkTime))
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

// telemetry lists the records of a kind, the highest number first.
func (s *Store) telemetry(ctx context.Context, kind string) ([]domain.Record, error) {
	recs, err := s.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
	slices.SortStableFunc(recs, func(a, b domain.Record) int { return telemetryNumber(b) - telemetryNumber(a) })
	return recs, err
}

func telemetryNumber(rec domain.Record) int {
	n, _ := strconv.Atoi(rec.ID) // somebody can make a record with another ID: that one is the oldest
	return n
}

func telemetryTime(rec domain.Record, prop string) time.Time {
	at, _ := time.Parse(checkTime, rec.StringProp(prop))
	return at
}

func returnedIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for err == nil && rows.Next() {
		var id string
		err = rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids, errors.Join(err, rows.Err(), rows.Close())
}
