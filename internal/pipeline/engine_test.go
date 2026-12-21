package pipeline

import (
	"context"
	"testing"

	"bright/internal/domain"
	"bright/internal/store"
)

func TestDeterministicPipelineExecution(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	task, _ := st.Create(ctx, "task", "t-pipe", map[string]any{"title": "Pipeline task", "status": "todo"})
	_, err = st.Create(ctx, "pipeline", "p-1", map[string]any{
		"title":  "Verify & Promote",
		"taskId": task.ID,
		"steps": []map[string]any{
			{"id": "s1", "name": "Echo check", "kind": "shell", "command": "echo PASS_TOKEN_42"},
			{"id": "s2", "name": "Gate token", "kind": "gate", "expect": "PASS_TOKEN_42"},
			{"id": "s3", "name": "Update task", "kind": "record", "action": "record.set", "args": map[string]any{"kind": "task", "id": task.ID, "key": "status", "value": "done"}},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	eng := NewEngine(st, nil, func(ctx context.Context, actionID string, args map[string]any) (any, error) {
		if actionID == "record.set" {
			return st.SetProperty(ctx, domain.Ref{Kind: args["kind"].(string), ID: args["id"].(string)}, args["key"].(string), args["value"])
		}
		return nil, nil
	})
	runRec, err := eng.Run(ctx, "p-1")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected passed run, got %+v", runRec)
	}
	reloaded, _ := st.Get(ctx, task.Ref())
	if reloaded.StringProp("status") != "done" {
		t.Fatalf("expected task promoted to done, got %q", reloaded.StringProp("status"))
	}
}
