package store

import (
	"context"
	"testing"
)

func TestStoreZeroMigrationAndRelations(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Create a brand new custom noun on the fly with zero migrations!
	_, err = st.Create(ctx, "noun", "deployment", map[string]any{
		"plural": "Deployments",
		"icon":   "🚀",
		"color":  "emerald",
	})
	if err != nil {
		t.Fatalf("create custom noun: %v", err)
	}
	rec, err := st.Create(ctx, "deployment", "dep-01", map[string]any{
		"title":   "prod-us-east",
		"version": "1.0.0",
		"healthy": true,
	})
	if err != nil {
		t.Fatalf("create custom record: %v", err)
	}

	// Ad-hoc property added on the fly
	updated, err := st.SetProperty(ctx, rec.Ref(), "rollbackSha", "abc1234")
	if err != nil {
		t.Fatalf("set ad-hoc prop: %v", err)
	}
	if got := updated.StringProp("rollbackSha"); got != "abc1234" {
		t.Fatalf("want abc1234, got %q", got)
	}

	// Relate to a task
	task, err := st.Create(ctx, "task", "t-1", map[string]any{"title": "Ship release"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := st.Relate(ctx, task.Ref(), "deploys", updated.Ref(), nil); err != nil {
		t.Fatalf("relate: %v", err)
	}
	rels, err := st.Related(ctx, task.Ref(), "")
	if err != nil || len(rels) != 1 {
		t.Fatalf("expected 1 relation, got %d err=%v", len(rels), err)
	}

	// Undo restores prior state
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	reloaded, err := st.Get(ctx, task.Ref())
	if err == nil {
		t.Fatalf("expected task creation undone, still got %+v", reloaded)
	}
}
