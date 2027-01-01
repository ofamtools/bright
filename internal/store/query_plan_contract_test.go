package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// TestQueryPlansHaveNoFullTableScans seeds a realistic SQLite store, runs ANALYZE,
// and verifies via EXPLAIN QUERY PLAN that hot store queries use indexes instead of
// full-table SCANs on records, relations, or events.
func TestQueryPlansHaveNoFullTableScans(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "query-plan-contract.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	// Seed realistic cardinalities across tables so ANALYZE reflects real table shapes.
	for i := range 80 {
		id := fmt.Sprintf("task-%03d", i)
		if _, err := st.Create(ctx, "task", id, map[string]any{
			"title":  fmt.Sprintf("Task %d", i),
			"status": "open",
		}); err != nil {
			t.Fatalf("create task %d: %v", i, err)
		}
	}
	for i := range 30 {
		paneID := fmt.Sprintf("pane-%03d", i)
		runID := fmt.Sprintf("run-%03d", i%10)
		if _, err := st.Create(ctx, "pane", paneID, map[string]any{
			"title":   fmt.Sprintf("Pane %d", i),
			"harness": "claude",
			"runId":   runID,
		}); err != nil {
			t.Fatalf("create pane %d: %v", i, err)
		}
		ansID := fmt.Sprintf("ans-%03d", i)
		if _, err := st.Create(ctx, "answer", ansID, map[string]any{
			"title": fmt.Sprintf("Answer %d", i),
			"runId": runID,
		}); err != nil {
			t.Fatalf("create answer %d: %v", i, err)
		}
		wtID := fmt.Sprintf("wt-%03d", i)
		if _, err := st.Create(ctx, "worktree", wtID, map[string]any{
			"title":  fmt.Sprintf("Worktree %d", i),
			"branch": fmt.Sprintf("feat/branch-%03d", i),
		}); err != nil {
			t.Fatalf("create worktree %d: %v", i, err)
		}
		if _, err := st.Relate(ctx,
			domain.Ref{Kind: "pane", ID: paneID},
			fmt.Sprintf("edge_%d", i%5),
			domain.Ref{Kind: "task", ID: fmt.Sprintf("task-%03d", i)},
			nil,
		); err != nil {
			t.Fatalf("relate %d: %v", i, err)
		}
	}
	for i := range 80 {
		turnID := fmt.Sprintf("turn-%03d", i)
		props := map[string]any{
			"paneId":    fmt.Sprintf("pane-%03d", i%30),
			"sessionId": fmt.Sprintf("sess-%03d", i%20),
			"prompt":    fmt.Sprintf("Prompt %d", i),
			"response":  fmt.Sprintf("Response %d", i),
			"hookOpen":  i < 3,
		}
		if i >= 4 {
			props["agentTaskCheckedAt"] = "2026-12-30T00:00:00Z"
		}
		if _, err := st.Create(ctx, "turn", turnID, props); err != nil {
			t.Fatalf("create turn %d: %v", i, err)
		}
	}

	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`ANALYZE`); err != nil {
		t.Fatalf("ANALYZE: %v", err)
	}

	turnSessionQ := tableQuery(domain.Query{Kind: "turn", IncludeArchived: true, Filters: map[string]string{"sessionId": "sess-005"}})
	worktreeBranchQ := tableQuery(domain.Query{Kind: "worktree", Filters: map[string]string{"branch": "feat/branch-005"}})
	paneRunQ := tableQuery(domain.Query{Kind: "pane", Filters: map[string]string{"runId": "run-003"}})
	answerRunQ := tableQuery(domain.Query{Kind: "answer", Filters: map[string]string{"runId": "run-003"}})

	cases := []struct {
		name      string
		query     string
		args      []any
		wantIndex string
	}{
		{
			name:  "paneIDUsed",
			query: paneIDUsedQuery,
			args:  []any{"pane-001"},
		},
		{
			name:      "RelationsOf(edge)",
			query:     `SELECT from_kind, from_id, edge, to_kind, to_id, meta_json, created_at FROM relations WHERE edge=? ORDER BY created_at DESC, from_kind, from_id, edge, to_kind, to_id`,
			args:      []any{"edge_1"},
			wantIndex: "idx_relations_edge",
		},
		{
			name:      "turn by sessionId",
			query:     turnSessionQ.text,
			args:      turnSessionQ.args,
			wantIndex: "idx_records_turn_session",
		},
		{
			name:      "turn with hookOpen",
			query:     `SELECT kind, id, props_json, created_at, updated_at, epoch FROM records WHERE kind='turn' AND json_extract(props_json, '$.hookOpen') IN (1, 'true') ORDER BY updated_at DESC`,
			wantIndex: "idx_records_turn_hook_open",
		},
		{
			name:      "turn with agentTaskCheckedAt IS NULL",
			query:     `SELECT kind, id, props_json, created_at, updated_at, epoch FROM records WHERE kind='turn' AND json_extract(props_json, '$.agentTaskCheckedAt') IS NULL ORDER BY created_at DESC`,
			wantIndex: "idx_records_turn_agent_task_unchecked",
		},
		{
			name:      "worktree by branch",
			query:     worktreeBranchQ.text,
			args:      worktreeBranchQ.args,
			wantIndex: "idx_records_worktree_branch",
		},
		{
			name:      "pane by runId",
			query:     paneRunQ.text,
			args:      paneRunQ.args,
			wantIndex: "idx_records_run_id",
		},
		{
			name:      "answer by runId",
			query:     answerRunQ.text,
			args:      answerRunQ.args,
			wantIndex: "idx_records_run_id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := db.Query("EXPLAIN QUERY PLAN "+tc.query, tc.args...)
			if err != nil {
				t.Fatalf("explain %s: %v", tc.name, err)
			}
			defer rows.Close()
			var lines []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatalf("scan plan %s: %v", tc.name, err)
				}
				lines = append(lines, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("plan rows %s: %v", tc.name, err)
			}
			fullPlan := strings.Join(lines, "; ")
			for _, line := range lines {
				if isFullTableScan(line) {
					t.Errorf("%s performs full-table scan: %q (full plan: %s)", tc.name, line, fullPlan)
				}
			}
			if tc.wantIndex != "" && !strings.Contains(fullPlan, tc.wantIndex) {
				t.Errorf("%s plan = %q, want index %s", tc.name, fullPlan, tc.wantIndex)
			}
		})
	}
}

func isFullTableScan(detail string) bool {
	for _, tbl := range []string{"SCAN records", "SCAN relations", "SCAN events"} {
		if strings.Contains(detail, tbl) &&
			!strings.Contains(detail, "USING INDEX") &&
			!strings.Contains(detail, "USING COVERING INDEX") {
			return true
		}
	}
	return false
}
