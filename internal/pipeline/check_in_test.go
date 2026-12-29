package pipeline

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestAnAgentStepPlansItsFirstCheckIn(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "pipeline", "p-1", map[string]any{
		"title": "Laundry", "steps": []map[string]any{{"id": "s1", "name": "Wash", "kind": "agent", "harness": "claude", "prompt": "go", "askDoneAfter": []int{4}}},
	}); err != nil {
		t.Fatal(err)
	}
	planned := make(chan domain.Ref, 1)
	defer st.Subscribe(func(ev domain.Event) {
		if ev.Ref.Kind == "check_in" {
			planned <- ev.Ref
		}
	})()
	eng := NewEngine(st, busyPane{}, nil)
	done := make(chan error, 1)
	go func() { _, err := eng.Run(ctx, "p-1"); done <- err }()
	var plan domain.Record
	select {
	case ref := <-planned:
		if plan, err = st.Get(ctx, ref); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing is planned")
	}
	if wait := domain.CheckInTime(plan, "dueAt").Sub(domain.CheckInTime(plan, "startedAt")); wait != 4*time.Minute || plan.StringProp("paneId") != "pane-1" {
		t.Errorf("the first question comes after %v: %v", wait, plan.Props)
	}
	runID, token := plan.StringProp("runId"), plan.StringProp("token")
	has := func(token string) bool {
		_, yes, err := RunOfAgent(ctx, st, runID, "s1", token)
		if err != nil {
			t.Fatal(err)
		}
		return yes
	}
	if !has(token) || has("another") {
		t.Error("it is not known which agent has the step")
	}
	if !eng.Advance(runID, "ok") {
		t.Fatal("the step does not wait")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if has(token) {
		t.Error("the step has ended")
	}
}

func TestTheQuestionNamesTheAnswersOfTheStep(t *testing.T) {
	step := StepSpec{ID: "look", StepFields: domain.StepFields{Handoff: true, Answers: map[string]domain.StepAnswer{"clean": {}, "again": {}}}}
	plan := domain.Record{Props: map[string]any{"text": "Ready?", "runId": "r", "paneId": "p", "token": "t"}}
	if text := CheckInMessage(step, plan); !strings.HasPrefix(text, "Ready?") || !strings.Contains(text, `--answer "<one of: again, clean>"`) || !strings.Contains(text, "--handoff") {
		t.Error(text)
	}
}
