package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/store"
)

func TestStatusCountsOnlyTheRunsThatTheEngineFollows(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	add := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Create(t.Context(), kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	add("pipeline", "p", map[string]any{"title": "Look", "useWorktree": false, "steps": []map[string]any{{"id": "g", "name": "Look", "kind": "gate", "expect": "APPROVE"}}})
	for id, status := range map[string]string{"r1": "running", "r2": "needs_input", "r3": "paused", "r4": "passed", "r5": "failed"} {
		add("run", id, map[string]any{"title": id, "pipelineId": "p", "status": status})
	}
	srv := NewServer(st, "")
	srv.pipeline.RunAsync("p")
	var ids []string
	for range 200 {
		if ids, _ = srv.pipeline.Active(); len(ids) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(ids) != 1 {
		t.Fatalf("the engine follows %v", ids)
	}
	defer func() { // a run writes files next to the database until it has ended
		srv.pipeline.Cancel(ids[0])
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if left, _ := srv.pipeline.Active(); len(left) == 0 {
				return
			}
		}
		t.Error("the cancelled run did not end")
	}()
	if active, left := srv.countRuns(time.Now().Add(time.Hour)); active != 1 || left != 3 {
		t.Errorf("active %d, left behind %d; want 1 and 3", active, left)
	}
}
