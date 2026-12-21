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

func TestReusableDefaultPipelinesRunForAnyTask(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// Both reusable starter pipelines must exist without --demo.
	tdd, err := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-tdd-7step"})
	if err != nil {
		t.Fatalf("expected default pipe-tdd-7step: %v", err)
	}
	if steps := LoadSteps(ctx, st, tdd); len(steps) != 7 {
		t.Fatalf("expected 7 steps on pipe-tdd-7step, got %d", len(steps))
	}

	task, err := st.Create(ctx, "task", "task-custom-42", map[string]any{
		"title":  "Fix reusable pipeline binding",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	eng := NewEngine(st, nil, func(ctx context.Context, actionID string, args map[string]any) (any, error) {
		if actionID == "record.set" {
			return st.SetProperty(ctx, domain.Ref{Kind: args["kind"].(string), ID: args["id"].(string)}, args["key"].(string), args["value"])
		}
		return nil, nil
	})
	runRec, err := eng.RunForTask(ctx, "pipe-delegate", task.ID)
	if err != nil {
		t.Fatalf("RunForTask: %v", err)
	}
	if runRec.StringProp("status") != "passed" {
		t.Fatalf("expected passed run, got %+v", runRec)
	}
	if runRec.StringProp("taskId") != task.ID || runRec.StringProp("taskTitle") != "Fix reusable pipeline binding" {
		t.Fatalf("expected run bound to task, got taskId=%q taskTitle=%q", runRec.StringProp("taskId"), runRec.StringProp("taskTitle"))
	}
	reloaded, _ := st.Get(ctx, task.Ref())
	if reloaded.StringProp("status") != "in_progress" {
		t.Fatalf("expected {{taskId}} expansion to mark task in_progress, got %q", reloaded.StringProp("status"))
	}
}
