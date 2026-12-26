package pipeline

import (
	"context"
	"errors"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/store"
)

func TestNextStep(t *testing.T) {
	steps := []StepSpec{{ID: "wash", Name: "Wash"}, {ID: "dry", Name: "Dry", LoopBackTo: "wash", MaxRetries: 1}}
	end := stepEnd{steps: steps, at: -1, memory: &stepMemory{}, logs: make([]StepResult, 2), manifest: &RunManifest{Steps: make([]StepArtifactEntry, 2)}}
	e := NewEngine(nil, nil, nil)
	at := func(i int, err error) stepNext {
		end.at, end.err = i, err
		return e.nextStep(context.Background(), end)
	}
	wet := errors.New("still wet")
	if n := at(-1, nil); n.to != 0 || n.back {
		t.Errorf("a run begins at %+v", n)
	}
	if n := at(0, nil); n.to != 1 || n.back {
		t.Errorf("after a step that passed comes %+v", n)
	}
	if n := at(1, wet); n.to != 0 || !n.back || n.say != "Looping back from Dry to Wash (retry 1/1)" {
		t.Errorf("a step with loopBackTo leads to %+v", n)
	}
	if n := at(1, wet); n.to != -1 || !errors.Is(n.why, wet) {
		t.Errorf("without a try left it leads to %+v", n)
	}
}

// TestFieldsThatAreNotBuiltAreRefused keeps a pipeline from running as if a field were obeyed.
func TestFieldsThatAreNotBuiltAreRefused(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := NewEngine(st, nil, nil)
	for field, value := range map[string]any{
		"answers": map[string]any{"clean": map[string]any{"go": "on"}}, "notBy": []string{"wash"}, "remember": "commit",
		"onlyWhenSent": true, "paneId": "pane-1", "cleanEnv": true,
	} {
		if _, err := st.Upsert(ctx, "pipeline", "p-"+field, map[string]any{"title": "Laundry"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Upsert(ctx, "step", "s-"+field, map[string]any{"name": "Dry", "stepKind": "shell", "command": "true", "pipelineId": "p-" + field, field: value}); err != nil {
			t.Fatal(err)
		}
		_, err := e.Run(ctx, "p-"+field)
		if err == nil || !strings.Contains(err.Error(), field) || !strings.Contains(err.Error(), "not built yet") {
			t.Errorf("%s: %v", field, err)
		}
	}
	if runs, _ := st.List(ctx, domain.Query{Kind: "run"}); len(runs) != 0 {
		t.Errorf("%d runs were made", len(runs))
	}
}

func TestSequenceEndsAfterAStepThatPassed(t *testing.T) {
	steps := []StepSpec{{Kind: "shell", Command: "echo a"}, {Kind: "shell", Command: "echo b"}, {Kind: "shell", Command: "echo c"}}
	res, err := RunSequence(context.Background(), steps, SequenceOptions{StopAfter: func(i int) bool { return i == 1 }})
	if err != nil || len(res.Steps) != 2 || res.Output != "b" {
		t.Errorf("it ran %d steps, the last one said %q: %v", len(res.Steps), res.Output, err)
	}
}
