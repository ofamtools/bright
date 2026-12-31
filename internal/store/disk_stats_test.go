package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestDiskStatsCompactAndLegacyAutoVacuumUpgrade(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	// Simulate a legacy database created before auto_vacuum=INCREMENTAL was enabled.
	st.mu.Lock()
	if _, err := st.db.ExecContext(ctx, `PRAGMA auto_vacuum=NONE; VACUUM;`); err != nil {
		st.mu.Unlock()
		t.Fatalf("set auto_vacuum=NONE: %v", err)
	}
	st.mu.Unlock()

	// Insert and delete bulky records, then prune the retained delete events so
	// legacy auto_vacuum=NONE leaves freed overflow pages on SQLite's freelist.
	payload := strings.Repeat("x", 16*1024)
	for i := range 25 {
		rec, err := st.Create(ctx, "document", "", map[string]any{"title": "bulk", "body": payload, "seq": i})
		if err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
		if err := st.Delete(ctx, rec.Ref()); err != nil {
			t.Fatalf("delete %d: %v", i, err)
		}
	}
	if _, err := st.TidyEvents(ctx, time.Now().AddDate(0, 0, 60)); err != nil {
		t.Fatalf("TidyEvents: %v", err)
	}

	before, err := st.DiskStats(ctx)
	if err != nil {
		t.Fatalf("DiskStats before: %v", err)
	}
	if !before.Measured || before.AutoVacuum != 0 || before.FreelistCount == 0 || before.TotalBytes() == 0 {
		t.Fatalf("unexpected before stats: %+v", before)
	}

	// Lower threshold to 1 MiB isn't needed if we test Compact directly, and also verify TidyVacuumIfNeeded threshold.
	if _, err := st.Upsert(ctx, "setting", VacuumFreelistMBSetting, map[string]any{"value": 1000}); err != nil {
		t.Fatalf("set high threshold: %v", err)
	}
	if compacted, err := st.TidyVacuumIfNeeded(ctx); err != nil || compacted {
		t.Fatalf("high threshold should skip compact: compacted=%v err=%v", compacted, err)
	}

	gotBefore, gotAfter, err := st.Compact(ctx)
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	if gotBefore.AutoVacuum != 0 {
		t.Fatalf("before auto_vacuum = %d, want 0", gotBefore.AutoVacuum)
	}
	if gotAfter.AutoVacuum != 2 {
		t.Fatalf("after auto_vacuum = %d, want 2 (INCREMENTAL)", gotAfter.AutoVacuum)
	}
	if gotAfter.FreelistCount != 0 {
		t.Fatalf("after freelist = %d, want 0", gotAfter.FreelistCount)
	}
	if gotAfter.PageCount >= gotBefore.PageCount {
		t.Fatalf("page count did not shrink: before=%d after=%d", gotBefore.PageCount, gotAfter.PageCount)
	}
}

func TestSQLFilterPushdownAndListOpenRuns(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	if _, err := st.Create(ctx, "turn", "t-1", map[string]any{"paneId": "pane-A", "prompt": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "t-2", map[string]any{"paneId": "pane-B", "prompt": "yo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "d-1", map[string]any{"title": "One", "contentHash": "ABC123"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "document", "d-2", map[string]any{"title": "Two", "contentHash": "DEF456"}); err != nil {
		t.Fatal(err)
	}

	// Verify case-insensitive filter pushdown matches Go MatchesFilters semantics.
	turns, err := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": "pane-a"}})
	if err != nil || len(turns) != 1 || turns[0].ID != "t-1" {
		t.Fatalf("turn filter pushdown got %v err=%v", turns, err)
	}
	docs, err := st.List(ctx, domain.Query{Kind: "document", Filters: map[string]string{"contentHash": "abc123"}})
	if err != nil || len(docs) != 1 || docs[0].ID != "d-1" {
		t.Fatalf("contentHash filter pushdown got %v err=%v", docs, err)
	}

	// Verify ListOpenRuns returns only non-terminal runs.
	if _, err := st.Create(ctx, "run", "r-pass", map[string]any{"pipelineId": "p1", "status": "passed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "run", "r-fail", map[string]any{"pipelineId": "p1", "status": "failed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "run", "r-cancel", map[string]any{"pipelineId": "p1", "status": "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "run", "r-run", map[string]any{"pipelineId": "p1", "status": "running"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "run", "r-wait", map[string]any{"pipelineId": "p1", "status": "queued"}); err != nil {
		t.Fatal(err)
	}

	openRuns, err := st.ListOpenRuns(ctx)
	if err != nil {
		t.Fatalf("ListOpenRuns: %v", err)
	}
	if len(openRuns) != 2 {
		t.Fatalf("ListOpenRuns got %d runs, want 2", len(openRuns))
	}
}
