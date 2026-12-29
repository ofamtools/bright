package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestDispatcherParityAndCompositions(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)
	_ = store.SeedDemo(ctx, st)

	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, nil, nil)
	disp := New(st, cat, nil, pipe)

	// 1. Define a brand new noun on the fly via catalog action
	res, err := disp.Execute(ctx, "noun.define", map[string]any{"kind": "incident", "icon": "🔥"})
	if err != nil {
		t.Fatalf("noun.define: %v", err)
	}
	if res.Message == "" {
		t.Fatal("expected message")
	}

	// 2. Promote a Slack message to a Task (high-level composed action)
	res, err = disp.Execute(ctx, "slack.promote_task", map[string]any{"id": "slk-801"})
	if err != nil {
		t.Fatalf("slack.promote_task: %v", err)
	}
	taskRec, ok := res.Data.(domain.Record)
	if !ok || taskRec.Kind != "task" {
		t.Fatalf("expected created task, got %+v", res.Data)
	}

	// 3. Run deterministic demo pipeline
	res, err = disp.Execute(ctx, "pipeline.run", map[string]any{"id": "pipe-verify"})
	if err != nil {
		t.Fatalf("pipeline.run: %v", err)
	}
	runRec := res.Data.(domain.Record)
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected passed pipeline run, got %+v", runRec)
	}
}
