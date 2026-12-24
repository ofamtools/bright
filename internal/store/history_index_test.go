package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// TestEventsQueriesUseIndexes verifies via EXPLAIN QUERY PLAN that RecordHistory and
// loadUndoneSeqsLocked use idx_events_ref and idx_events_undone on both fresh stores and
// pre-existing store files created without those indexes and reopened.
func TestEventsQueriesUseIndexes(t *testing.T) {
	explain := func(t *testing.T, path, query string, args ...any) string {
		t.Helper()
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var details []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			details = append(details, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return strings.Join(details, "; ")
	}
	checkPlans := func(t *testing.T, path string) {
		t.Helper()
		histPlan := explain(t, path, recordHistoryQuery, "task", "t1")
		if !strings.Contains(histPlan, "USING INDEX idx_events_ref") {
			t.Errorf("recordHistoryQuery plan = %q, want USING INDEX idx_events_ref", histPlan)
		}
		undonePlan := explain(t, path, undoneSeqsQuery)
		if !strings.Contains(undonePlan, "USING INDEX idx_events_undone") {
			t.Errorf("undoneSeqsQuery plan = %q, want USING INDEX idx_events_undone", undonePlan)
		}
	}

	// 1. Fresh store file.
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	st, err := Open(freshPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(context.Background(), "task", "t1", map[string]any{"title": "T1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	checkPlans(t, freshPath)

	// 2. Existing store file created without the events indexes, then reopened via Open.
	legacyPath := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
		CREATE TABLE records (
			kind TEXT NOT NULL, id TEXT NOT NULL, props_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL, epoch INTEGER NOT NULL DEFAULT 1,
			PRIMARY KEY (kind, id)
		);
		CREATE TABLE relations (
			from_kind TEXT NOT NULL, from_id TEXT NOT NULL, edge TEXT NOT NULL,
			to_kind TEXT NOT NULL, to_id TEXT NOT NULL, meta_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL, PRIMARY KEY (from_kind, from_id, edge, to_kind, to_id)
		);
		CREATE TABLE events (
			seq INTEGER PRIMARY KEY AUTOINCREMENT, ts TEXT NOT NULL, kind TEXT NOT NULL,
			ref_kind TEXT NOT NULL, ref_id TEXT NOT NULL, payload_json TEXT NOT NULL DEFAULT '{}'
		);
		INSERT INTO events(ts, kind, ref_kind, ref_id, payload_json) VALUES('2026-12-23T00:00:00Z', 'record.created', 'task', 't1', '{}');
	`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	checkPlans(t, legacyPath)
}
