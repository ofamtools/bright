package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedNewUISettings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	margin, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.scrolloff"})
	if err != nil {
		t.Fatalf("get ui.scrolloff: %v", err)
	}
	if margin.IntProp("value") != 3 {
		t.Errorf("ui.scrolloff value = %v, want 3", margin.Props["value"])
	}
	if margin.StringProp("valueType") != "int" {
		t.Errorf("ui.scrolloff valueType = %q, want int", margin.StringProp("valueType"))
	}
	if margin.StringProp("category") != "navigation" {
		t.Errorf("ui.scrolloff category = %q, want navigation", margin.StringProp("category"))
	}
	if margin.StringProp("title") != "Scrolloff Margin" {
		t.Errorf("ui.scrolloff title = %q", margin.StringProp("title"))
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.dot_scroll_margin"}); err == nil {
		t.Errorf("legacy duplicate ui.dot_scroll_margin should not be seeded")
	}

	pinned, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.pinned_pages"})
	if err != nil {
		t.Fatalf("get ui.pinned_pages: %v", err)
	}
	if pinned.StringProp("value") != "" {
		t.Errorf("ui.pinned_pages value = %q, want empty", pinned.StringProp("value"))
	}
	if pinned.StringProp("valueType") != "string" {
		t.Errorf("ui.pinned_pages valueType = %q, want string", pinned.StringProp("valueType"))
	}
	if pinned.StringProp("category") != "navigation" {
		t.Errorf("ui.pinned_pages category = %q, want navigation", pinned.StringProp("category"))
	}
	if pinned.StringProp("title") != "Pinned Top-Bar Pages" {
		t.Errorf("ui.pinned_pages title = %q", pinned.StringProp("title"))
	}

	// Re-seeding preserves user edits.
	if _, err := st.SetProperty(ctx, margin.Ref(), "value", 5); err != nil {
		t.Fatalf("set margin: %v", err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("re-seed: %v", err)
	}
	got, err := st.Get(ctx, margin.Ref())
	if err != nil {
		t.Fatalf("get after re-seed: %v", err)
	}
	if got.IntProp("value") != 5 {
		t.Errorf("re-seed overwrote user value: got %d, want 5", got.IntProp("value"))
	}
}

func TestConnectedGraphCachesRepeatedLookupsAndEdges(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	root, err := st.Create(ctx, "task", "t-root", map[string]any{"title": "Root"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := st.Create(ctx, "document", "d-1", map[string]any{"title": "Doc 1"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := st.Create(ctx, "task", "t-peer", map[string]any{"title": "Peer"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.Create(ctx, "lane", "l-1", map[string]any{"title": "Lane 1"})
	if err != nil {
		t.Fatal(err)
	}

	// Multiple distinct edges between root and doc, plus a dangling edge to a missing target.
	for _, edge := range []string{"references", "tracks", "implements"} {
		if _, err := st.Relate(ctx, root.Ref(), edge, doc.Ref(), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Relate(ctx, root.Ref(), "references", domain.Ref{Kind: "document", ID: "missing-doc"}, nil); err != nil {
		t.Fatal(err)
	}
	// Shared 2-hop neighbor reachable via both doc and other.
	if _, err := st.Relate(ctx, root.Ref(), "tracks", other.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, doc.Ref(), "relates_to", peer.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, other.Ref(), "relates_to", peer.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, doc.Ref(), "relates_to", domain.Ref{Kind: "task", ID: "missing-2hop"}, nil); err != nil {
		t.Fatal(err)
	}

	g, err := st.ConnectedGraph(ctx, root.Ref(), 2)
	if err != nil {
		t.Fatalf("ConnectedGraph: %v", err)
	}
	if g.Root.Ref() != root.Ref() {
		t.Fatalf("root = %s, want %s", g.Root.Ref(), root.Ref())
	}
	// 3 edges to doc + 1 edge to other = 4 direct nodes (missing-doc skipped).
	if len(g.Direct) != 4 {
		t.Fatalf("direct count = %d, want 4: %+v", len(g.Direct), g.Direct)
	}
	// Peer appears once in Indirect despite being reachable through 3 edges to doc + 1 edge to other.
	if len(g.Indirect) != 1 || g.Indirect[0].Record.Ref() != peer.Ref() {
		t.Fatalf("indirect = %+v, want single peer %s", g.Indirect, peer.Ref())
	}
}

func TestRecordHistoryLimitBatchingAndUndoneScoping(t *testing.T) {
	ctx := ByUser(context.Background())
	dbPath := filepath.Join(t.TempDir(), "history_perf.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// Empty history returns nil with zero errors.
	empty, err := st.RecordHistory(ctx, domain.Ref{Kind: "task", ID: "no-such-task"}, 10)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty history = (%v, %v), want (nil, nil)", empty, err)
	}

	target, err := st.Create(ctx, "task", "t-hist", map[string]any{"title": "v0"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.Create(ctx, "task", "t-other", map[string]any{"title": "other0"})
	if err != nil {
		t.Fatal(err)
	}

	// Create 35 real updates on target so limit=10 stops early, and also inject 25 no-op
	// record.updated rows to verify multi-batch pagination when empty-diff events are skipped.
	for i := 1; i <= 35; i++ {
		if _, err := st.SetProperty(ctx, target.Ref(), "title", fmt.Sprintf("v%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.SetProperty(ctx, other.Ref(), "title", "other1"); err != nil {
		t.Fatal(err)
	}
	// Undo other's update, then undo target's latest update.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo other: %v", err)
	}
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo target: %v", err)
	}

	// Inject 25 empty-diff record.updated rows newer than all real updates to force batch pagination.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	for i := 0; i < 25; i++ {
		if _, err := rawDB.Exec(
			`INSERT INTO events(ts, kind, ref_kind, ref_id, payload_json) VALUES('2026-12-24T00:00:00Z', 'record.updated', 'task', 't-hist', '{}')`,
		); err != nil {
			t.Fatal(err)
		}
	}

	hist, err := st.RecordHistory(ctx, target.Ref(), 10)
	if err != nil {
		t.Fatalf("RecordHistory: %v", err)
	}
	if len(hist) != 10 {
		t.Fatalf("history len = %d, want 10", len(hist))
	}
	if !hist[0].Undone {
		t.Errorf("expected newest change set seq=%d to be marked Undone", hist[0].Seq)
	}
	if hist[1].Undone {
		t.Errorf("expected second change set seq=%d not to be marked Undone", hist[1].Seq)
	}

	// Verify EXPLAIN QUERY PLAN uses indexes for all three history queries (zero table scan).
	explain := func(query string, args ...any) string {
		rows, err := rawDB.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatalf("explain %q: %v", query, err)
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
		return strings.Join(details, "; ")
	}
	if plan := explain(recordHistoryQuery+" LIMIT ?", "task", "t-hist", 30); !strings.Contains(plan, "USING INDEX idx_events_ref") {
		t.Errorf("limited recordHistoryQuery plan = %q, want USING INDEX idx_events_ref", plan)
	}
	if plan := explain(recordHistoryBeforeQuery, "task", "t-hist", 100, 30); !strings.Contains(plan, "USING INDEX idx_events_ref") {
		t.Errorf("recordHistoryBeforeQuery plan = %q, want USING INDEX idx_events_ref", plan)
	}
	if plan := explain(undoneSeqsForRefQuery, "task", "t-hist"); !strings.Contains(plan, "USING INDEX") {
		t.Errorf("undoneSeqsForRefQuery plan = %q, want USING INDEX", plan)
	}
}

// A write that names the same records as before leaves the table of relations as it is, and a
// Mirror has no relation to take in. Only what came or went is written.
func TestAWriteLeavesUnchangedAutomaticRelationsAlone(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ctx := t.Context()
	task := domain.Ref{Kind: "task", ID: "t1"}
	hand := domain.Ref{Kind: "document", ID: "d1"}
	save(t, st, task, map[string]any{"title": "Task", "projectId": "p1", "parentId": "t0"})
	if _, err := st.Relate(ctx, task, "references", hand, nil); err != nil {
		t.Fatal(err)
	}
	m := newMirror(st)
	if _, err := m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	made := func() map[string]string {
		t.Helper()
		rels, err := st.AllRelations(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, rel := range rels {
			if rel.From == task {
				out[rel.Edge+" "+rel.To.String()] = rel.CreatedAt.String()
			}
		}
		return out
	}
	before := made()
	for _, tc := range []struct {
		name         string
		patch        map[string]any
		links        int
		gone, coming string
	}{
		{"no reference", map[string]any{"title": "Other"}, 0, "", ""},
		{"another project", map[string]any{"projectId": "p2"}, 2, "projectId project:p1", "projectId project:p2"},
		{"no parent", map[string]any{"parentId": ""}, 1, "parentId task:t0", ""},
	} {
		if _, err := st.Patch(ctx, task, tc.patch); err != nil {
			t.Fatal(err)
		}
		changes, err := m.Refresh(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(changes.Links()); changes.Whole() || got != tc.links {
			t.Errorf("%s: the mirror took in %d relations, want %d", tc.name, got, tc.links)
		}
		after := made()
		if tc.coming != "" {
			if after[tc.coming] == "" {
				t.Errorf("%s: %q is missing", tc.name, tc.coming)
			}
			before[tc.coming] = after[tc.coming]
		}
		delete(before, tc.gone)
		if !maps.Equal(before, after) {
			t.Errorf("%s: relations and their times are %v, want %v", tc.name, after, before)
		}
	}
}

// SQLite does the cutting only when it can tell by itself which records come first.
func TestSQLiteCutsOnlyWhatNeedsNoGo(t *testing.T) {
	for name, tc := range map[string]struct {
		q    domain.Query
		cuts bool
	}{
		"plain":    {domain.Query{Kind: "task", Limit: 5}, true},
		"no limit": {domain.Query{Kind: "task"}, false},
		"filter":   {domain.Query{Kind: "task", Limit: 5, Filters: map[string]string{"status": "todo"}}, false},
		"tag":      {domain.Query{Kind: "task", Limit: 5, Tag: "red"}, false},
		"search":   {domain.Query{Kind: "task", Limit: 5, Search: "x"}, false},
		"sort":     {domain.Query{Kind: "task", Limit: 5, SortBy: "title"}, false},
	} {
		if text := tableQuery(tc.q).text; strings.Contains(text, " LIMIT ") != tc.cuts {
			t.Errorf("%s: SQLite cuts = %v, want %v: %s", name, !tc.cuts, tc.cuts, text)
		}
	}
}
