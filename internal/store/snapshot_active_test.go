package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

func TestWindowShownActiveAndMarkedCount(t *testing.T) {
	st := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ctx := t.Context()

	save(t, st, domain.Ref{Kind: "setting", ID: WindowLazyMinSetting}, map[string]any{"value": 0})
	t1 := domain.Ref{Kind: "task", ID: "t-1"}
	t2 := domain.Ref{Kind: "task", ID: "t-2"}
	tArch := domain.Ref{Kind: "task", ID: "t-arch"}
	coldStage := domain.Ref{Kind: "stage_log", ID: "sl-1"}

	save(t, st, t1, map[string]any{"title": "One", "marked": true})
	save(t, st, t2, map[string]any{"title": "Two"})
	save(t, st, tArch, map[string]any{"title": "Archived", "marked": true, "archived": true})
	save(t, st, coldStage, map[string]any{"title": "Cold Stage", "marked": true, "body": "huge log"})

	w := openWindow(t, st)

	// stage_log must start cold by default, and ShownActive / ShownActiveOf must NOT warm it.
	if w.Latest().holds(coldStage) {
		t.Fatal("stage_log should be cold by default in Window")
	}
	if _, ok := w.ShownActive(coldStage); ok {
		t.Fatal("ShownActive must not return cold records")
	}
	if got := w.ShownActiveOf("stage_log", nil); len(got) != 0 {
		t.Fatalf("ShownActiveOf(stage_log) = %d, want 0 while cold", len(got))
	}
	if got := w.MarkedCount(); got != 1 {
		t.Fatalf("MarkedCount = %d, want 1 (only active warm t-1)", got)
	}

	// Warm active lookups and archived exclusion.
	if rec, ok := w.ShownActive(t1); !ok || rec.Title() != "One" {
		t.Fatalf("ShownActive(t-1) = (%v, %v), want One", rec, ok)
	}
	if _, ok := w.ShownActive(tArch); ok {
		t.Fatal("ShownActive must exclude archived records")
	}
	active := w.ShownActiveOf("task", nil)
	if len(active) != 2 {
		t.Fatalf("ShownActiveOf(task) = %d, want 2", len(active))
	}
	var visited []string
	w.ForEachShownActive("task", func(rec domain.Record) { visited = append(visited, rec.ID) })
	if len(visited) != 2 || !slices.Contains(visited, "t-1") || !slices.Contains(visited, "t-2") {
		t.Fatalf("ForEachShownActive(task) = %v, want t-1 and t-2", visited)
	}

	// Optimistic overlay updates ShownActive and MarkedCount immediately.
	rec2, _ := w.ShownActive(t2)
	var ch optimistic.Change
	ch = ch.Set(rec2, map[string]any{"marked": true, "title": "Two Optimistic"})
	req := st.memory.begin(ch, time.Now())
	if _, err := w.Show(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.MarkedCount(); got != 2 {
		t.Fatalf("MarkedCount after optimistic mark = %d, want 2", got)
	}
	if rec, ok := w.ShownActive(t2); !ok || rec.Title() != "Two Optimistic" {
		t.Fatalf("ShownActive(t-2) under optimistic overlay = (%v, %v)", rec, ok)
	}
	// Failed receipt rolls back optimistic overlay cleanly.
	st.memory.settle(optimistic.Refused(req.ID(), ErrNotFound))
	if _, err := w.Show(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.MarkedCount(); got != 1 {
		t.Fatalf("MarkedCount after optimistic rollback = %d, want 1", got)
	}

	// Archiving t-1 drops MarkedCount to 0; unarchiving restores it to 1.
	if _, err := st.Archive(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Show(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.MarkedCount(); got != 0 {
		t.Fatalf("MarkedCount after archiving t-1 = %d, want 0", got)
	}
	if _, err := st.Unarchive(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Show(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.MarkedCount(); got != 1 {
		t.Fatalf("MarkedCount after unarchiving t-1 = %d, want 1", got)
	}

	// Warming stage_log brings its marked record into MarkedCount too.
	comes(t, w, "stage_log warms on demand", func() bool {
		return len(w.List(domain.Query{Kind: "stage_log"})) == 1
	})
	if got := w.MarkedCount(); got != 2 {
		t.Fatalf("MarkedCount after warming stage_log = %d, want 2", got)
	}
}
