package pipeline

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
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

func TestPipelineStepsExecuteStrictlySerially(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	task, _ := st.Create(ctx, "task", "task-serial-1", map[string]any{"title": "Serial check", "status": "todo"})
	_, err = st.Create(ctx, "pipeline", "pipe-serial", map[string]any{
		"title": "Serial 3-Stage Test",
		"steps": []map[string]any{
			{"id": "st1", "name": "1. Agent Stage", "kind": "agent", "harness": "shell", "prompt": "stage 1"},
			{"id": "st2", "name": "2. Human QA Gate", "kind": "gate", "expect": "APPROVE", "prompt": "Approve QA"},
			{"id": "st3", "name": "3. Land Task", "kind": "record", "action": "record.set", "args": map[string]any{"kind": "task", "id": "{{taskId}}", "key": "status", "value": "done"}},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	m := mux.New(nil)
	defer m.StopAll()
	eng := NewEngine(st, m, func(ctx context.Context, actionID string, args map[string]any) (any, error) {
		if actionID == "record.set" {
			return st.SetProperty(ctx, domain.Ref{Kind: args["kind"].(string), ID: args["id"].(string)}, args["key"].(string), args["value"])
		}
		return nil, nil
	})

	doneCh := make(chan domain.Record, 1)
	go func() {
		r, _ := eng.RunForTask(ctx, "pipe-serial", task.ID)
		doneCh <- r
	}()

	// Wait until Step 1 spawns its pane and blocks serially.
	var runID string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.List(ctx, domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "pipe-serial"}})
		if len(runs) > 0 {
			logs := ParseStepLogs(runs[0])
			if len(logs) == 3 && logs[0].Status == "running" && logs[0].PaneID != "" {
				runID = runs[0].ID
				if logs[1].Status != "pending" || logs[2].Status != "pending" {
					t.Fatalf("steps ran in parallel! logs=%+v", logs)
				}
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if runID == "" {
		t.Fatalf("step 1 never entered running state with paneId")
	}

	// Verify Step 1 stays blocked (does NOT advance prematurely!)
	time.Sleep(200 * time.Millisecond)
	if len(m.List()) != 1 {
		t.Fatalf("expected exactly 1 live pane during step 1, got %d", len(m.List()))
	}
	select {
	case r := <-doneCh:
		t.Fatalf("pipeline finished prematurely before step 1 completed: %+v", r)
	default:
	}

	// Advance Step 1 -> Step 2 (QA approval gate) must now block in needs_input!
	if !eng.Advance(runID, "stage 1 done") {
		t.Fatalf("failed to advance step 1")
	}
	reachedGate := false
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r, err := st.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err == nil {
			logs := ParseStepLogs(r)
			if len(logs) == 3 && logs[0].Status == "passed" && logs[1].Status == "needs_input" && logs[2].Status == "pending" {
				reachedGate = true
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !reachedGate {
		t.Fatalf("expected step 2 QA gate to block in needs_input while step 3 stays pending")
	}

	// Approve Step 2 -> Step 3 runs and completes the pipeline!
	if !eng.Advance(runID, "QA approved") {
		t.Fatalf("failed to approve step 2 gate")
	}
	select {
	case finalRun := <-doneCh:
		if finalRun.StringProp("status") != "passed" {
			t.Fatalf("expected passed run, got %+v", finalRun)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for pipeline completion after gate approval")
	}
	reloaded, _ := st.Get(ctx, task.Ref())
	if reloaded.StringProp("status") != "done" {
		t.Fatalf("expected task status=done after step 3, got %q", reloaded.StringProp("status"))
	}
}

func TestPipelineEnvVarsAndSignalStepCompletion(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	task, _ := st.Create(ctx, "task", "task-sig-1", map[string]any{"title": "Signal completion check", "status": "todo"})
	_, err = st.Create(ctx, "pipeline", "pipe-signal", map[string]any{
		"title": "Env+MCP Signal Test",
		"steps": []map[string]any{
			{"id": "st-env", "name": "1. Env Agent Stage", "kind": "agent", "harness": "shell", "prompt": "run stage"},
			{"id": "st-gate", "name": "2. Verify Summary Passed", "kind": "gate", "expect": "SPEC_VERIFIED_OK"},
		},
	})
	if err != nil {
		t.Fatalf("create pipeline: %v", err)
	}

	m := mux.New(nil)
	defer m.StopAll()
	eng := NewEngine(st, m, nil)

	doneCh := make(chan domain.Record, 1)
	go func() {
		r, _ := eng.RunForTask(ctx, "pipe-signal", task.ID)
		doneCh <- r
	}()

	// Wait until Step 1 spawns and persists its paneId + token.
	var runID, paneID, stepToken string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := st.List(ctx, domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "pipe-signal"}})
		if len(runs) > 0 {
			logs := ParseStepLogs(runs[0])
			if len(logs) == 2 && logs[0].Status == "running" && logs[0].PaneID != "" && logs[0].Token != "" {
				runID = runs[0].ID
				paneID = logs[0].PaneID
				stepToken = logs[0].Token
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if runID == "" || paneID == "" || stepToken == "" {
		t.Fatalf("expected running step 1 with paneId and stepToken")
	}

	// Wait briefly for login shell prompt to initialize, then verify BRIGHT_* env vars!
	time.Sleep(250 * time.Millisecond)
	_ = m.SendLine(paneID, "echo ENV:$MABUCHII_RUN_ID:$MABUCHII_STEP_ID:$MABUCHII_PANE_ID:$MABUCHII_STEP_TOKEN", true)
	wantLine := "ENV:" + runID + ":st-env:" + paneID + ":" + stepToken
	sawEnv := false
	deadline = time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		snap, _ := m.SnapshotText(paneID)
		if len(snap) > 0 && containsText(snap, wantLine) {
			sawEnv = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sawEnv {
		snap, _ := m.SnapshotText(paneID)
		t.Fatalf("expected child pane to inherit BRIGHT_* env vars %q, got:\n%s", wantLine, snap)
	}

	// A wrong token signal must be IGNORED (pipeline stays blocked on Step 1).
	_, _ = st.Upsert(ctx, "step_signal", StepSignalID(runID, "st-env"), map[string]any{
		"runId": runID, "stepId": "st-env", "paneId": paneID, "token": "wrong-token", "status": "passed", "summary": "BAD",
	})
	time.Sleep(150 * time.Millisecond)
	select {
	case r := <-doneCh:
		t.Fatalf("pipeline advanced on wrong token! %+v", r)
	default:
	}

	// Now submit the valid signal (same write performed by MCP `pipeline.complete_step` / CLI `mabu pipeline complete_step`).
	_, _ = st.Upsert(ctx, "step_signal", StepSignalID(runID, "st-env"), map[string]any{
		"runId": runID, "stepId": "st-env", "paneId": paneID, "token": stepToken, "status": "passed", "summary": "SPEC_VERIFIED_OK",
	})

	select {
	case finalRun := <-doneCh:
		if finalRun.StringProp("status") != "passed" {
			t.Fatalf("expected pipeline passed via step_signal -> gate, got %+v", finalRun)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for pipeline to advance after valid step_signal")
	}
}

func containsText(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
