package store

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestTaskCompletedAtFollowsStatus(t *testing.T) {
	ctx := ByUser(context.Background())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	ref := domain.Ref{Kind: "task", ID: "t1"}
	get := func() string {
		t.Helper()
		r, err := st.Get(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		return r.StringProp("completedAt")
	}
	patch := func(props map[string]any) {
		t.Helper()
		if _, err := st.Patch(ctx, ref, props); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := st.Create(ctx, "task", "t1", map[string]any{"title": "One", "status": "in_progress"}); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != "" {
		t.Fatalf("unfinished task has completedAt %q", got)
	}
	patch(map[string]any{"status": "done"})
	stamped := get()
	if at, err := time.Parse(time.RFC3339, stamped); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("done task completedAt = %q (%v)", stamped, err)
	}
	patch(map[string]any{"title": "Renamed"}) // another edit does not move it
	if got := get(); got != stamped {
		t.Fatalf("an edit moved completedAt: %q -> %q", stamped, got)
	}
	patch(map[string]any{"completedAt": "2026-01-02T03:04:05Z"}) // it is an ordinary editable property
	if got := get(); got != "2026-01-02T03:04:05Z" {
		t.Fatalf("edited completedAt = %q", got)
	}
	patch(map[string]any{"status": "todo"})
	if got := get(); got != "" {
		t.Fatalf("reopened task keeps completedAt %q", got)
	}
	if _, err := st.Undo(ctx); err != nil { // back to done, with the time it had
		t.Fatal(err)
	}
	if got := get(); got != "2026-01-02T03:04:05Z" {
		t.Fatalf("undo of reopen: completedAt = %q", got)
	}
	patch(map[string]any{"status": "review"})
	patch(map[string]any{"status": "done"})
	if _, err := st.Undo(ctx); err != nil { // undo of finishing clears it again
		t.Fatal(err)
	}
	if r, _ := st.Get(ctx, ref); r.StringProp("status") != "review" || r.StringProp("completedAt") != "" {
		t.Fatalf("undo of done: status %q completedAt %q", r.StringProp("status"), r.StringProp("completedAt"))
	}
	if done, err := st.Create(ctx, "task", "t2", map[string]any{"title": "Two", "status": "done"}); err != nil || done.StringProp("completedAt") == "" {
		t.Fatalf("task created done: completedAt %q, err %v", done.StringProp("completedAt"), err)
	}
}
