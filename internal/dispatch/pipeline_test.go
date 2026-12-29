package dispatch

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestPipelineStepCRUDActions(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	eng := pipeline.NewEngine(st, nil, nil)
	disp := New(st, cat, nil, eng)

	pipeRec, err := st.Create(ctx, "pipeline", "pipe-crud", map[string]any{"title": "My Custom Pipeline"})
	if err != nil {
		t.Fatal(err)
	}

	// Add two steps cleanly without touching JSON
	res1, err := disp.Execute(ctx, "pipeline.add_step", map[string]any{
		"pipelineId": pipeRec.ID,
		"name":       "Implement feature",
		"stepKind":   "agent",
		"harness":    "claude",
		"prompt":     "Build it cleanly",
	})
	if err != nil {
		t.Fatalf("pipeline.add_step 1: %v", err)
	}
	step1 := res1.Data.(domain.Record)

	res2, err := disp.Execute(ctx, "pipeline.add_step", map[string]any{
		"pipelineId": pipeRec.ID,
		"name":       "Run tests",
		"stepKind":   "shell",
		"command":    "go test ./...",
	})
	if err != nil {
		t.Fatalf("pipeline.add_step 2: %v", err)
	}
	step2 := res2.Data.(domain.Record)

	steps, err := pipeline.LoadStepRecords(ctx, st, pipeRec)
	if err != nil || len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d (err=%v)", len(steps), err)
	}
	if steps[0].ID != step1.ID || steps[1].ID != step2.ID {
		t.Fatalf("unexpected initial order: %s, %s", steps[0].ID, steps[1].ID)
	}

	// Move step2 up above step1
	if _, err := disp.Execute(ctx, "pipeline.move_step", map[string]any{
		"pipelineId": pipeRec.ID,
		"stepId":     step2.ID,
		"direction":  "up",
	}); err != nil {
		t.Fatalf("pipeline.move_step: %v", err)
	}
	steps, _ = pipeline.LoadStepRecords(ctx, st, pipeRec)
	if steps[0].ID != step2.ID || steps[1].ID != step1.ID {
		t.Fatalf("expected step2 first after move up, got %s, %s", steps[0].ID, steps[1].ID)
	}

	// Remove step1 (detaching and archiving)
	if _, err := disp.Execute(ctx, "pipeline.remove_step", map[string]any{
		"pipelineId": pipeRec.ID,
		"stepId":     step1.ID,
		"delete":     true,
	}); err != nil {
		t.Fatalf("pipeline.remove_step: %v", err)
	}
	steps, _ = pipeline.LoadStepRecords(ctx, st, pipeRec)
	if len(steps) != 1 || steps[0].ID != step2.ID {
		t.Fatalf("expected only step2 remaining, got %+v", steps)
	}
}

func TestPipelinePauseAndResumeDispatch(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	eng := pipeline.NewEngine(st, nil, nil)
	disp := New(st, cat, nil, eng)

	_, err = st.Create(ctx, "pipeline", "pipe-disp-pause", map[string]any{
		"title":       "Dispatch Pause Test",
		"useWorktree": false,
		"steps": []map[string]any{
			{"id": "s1", "name": "Approval Gate", "kind": "gate", "expect": "APPROVE"},
			{"id": "s2", "name": "Echo Done", "kind": "shell", "command": "echo resumed_ok"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan domain.Record, 1)
	go func() {
		r, _ := eng.Run(ctx, "pipe-disp-pause")
		doneCh <- r
	}()

	var runID string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.List(ctx, domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "pipe-disp-pause"}})
		if len(runs) > 0 && runs[0].StringProp("status") == "needs_input" {
			runID = runs[0].ID
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if runID == "" {
		t.Fatalf("run never entered needs_input")
	}

	if _, err := disp.Execute(ctx, "pipeline.pause", map[string]any{"runId": runID}); err != nil {
		t.Fatalf("pipeline.pause: %v", err)
	}
	if _, err := disp.Execute(ctx, "pipeline.advance", map[string]any{"runId": runID, "note": "approved"}); err != nil {
		t.Fatalf("pipeline.advance: %v", err)
	}

	paused := false
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := st.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if r.StringProp("status") == "paused" {
			paused = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !paused {
		t.Fatalf("expected run status=paused")
	}

	if _, err := disp.Execute(ctx, "pipeline.resume", map[string]any{"runId": runID}); err != nil {
		t.Fatalf("pipeline.resume: %v", err)
	}

	select {
	case finalRun := <-doneCh:
		if finalRun.StringProp("status") != "passed" {
			t.Fatalf("expected passed after resume, got %q", finalRun.StringProp("status"))
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for resumed run to pass")
	}
}
