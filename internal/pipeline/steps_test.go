package pipeline

import (
	"encoding/json"
	"reflect"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// A field that StepSpecs forgets is one that neither the page nor a run knows of.
func TestEveryFieldOfAStepComesThrough(t *testing.T) {
	ten := 10
	want := StepSpec{
		ID: "s", Name: "Wash", Kind: "shell", Command: "c", Expect: "e", Harness: "h", Prompt: "p", Action: "a", Args: map[string]any{"n": "1"},
		LoopBackTo: "x", MaxRetries: 2, AutoFreshRetries: 1, SilentAutoRetrySec: 90, RequireCleanTree: true, CommitAfterStep: true, LockedFiles: []string{"f"}, ContractSHA: "sha",
		StepFields: domain.StepFields{
			Answers: map[string]domain.StepAnswer{"clean": {Go: "on", To: "x", NeedsReason: true, Times: 2, Then: "end", Skip: []string{"y"}}},
			NotBy:   []string{"x"}, Remember: "commit", OnlyWhenSent: true, PaneID: "pane-1", CleanEnv: true,
			Handoff: true, Model: "small", WhenDone: "stop",
			CheckInFields: domain.CheckInFields{
				NoCheckIns: true, AskDoneAfter: []int{1}, AskDoneText: "d", AskLongAfter: 2, AskLongEvery: 3, AskLongText: "l",
				AskStuckAfter: &ten, AskStuckEvery: &ten, AskStuckAgain: &ten, AskStuckText: "s",
			},
		},
	}
	for _, part := range []reflect.Value{reflect.ValueOf(want), reflect.ValueOf(want.StepFields), reflect.ValueOf(want.CheckInFields)} {
		for i := range part.NumField() {
			if f := part.Type().Field(i); f.Tag.Get("json") != "-" && part.Field(i).IsZero() {
				t.Errorf("this test has nothing in the field %s", f.Name)
			}
		}
	}
	var props map[string]any
	raw, _ := json.Marshal(want)
	if err := json.Unmarshal(raw, &props); err != nil {
		t.Fatal(err)
	}
	props["stepKind"] = props["kind"]
	delete(props, "kind")
	if got := StepSpecs([]domain.Record{{Kind: "step", ID: "s", Props: props}}); !reflect.DeepEqual(got, []StepSpec{want}) {
		t.Errorf("got %+v\nnot %+v", got, want)
	}
}

func TestAPipelineWhoseStepsWereTakenOutStaysEmpty(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	old := []any{map[string]any{"id": "old", "name": "Old", "kind": "shell", "command": "exit 1"}}
	pipe, err := st.Create(t.Context(), "pipeline", "p", map[string]any{"title": "Wash", "useWorktree": false, "steps": old})
	if err != nil {
		t.Fatal(err)
	}
	if steps := LoadSteps(t.Context(), st, pipe); len(steps) != 1 || steps[0].ID != "old" {
		t.Fatalf("before it had any records its steps are %v", steps)
	}
	step, err := st.Create(t.Context(), "step", "s", map[string]any{"name": "New", "stepKind": "shell", "command": "true", "pipelineId": "p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(t.Context(), pipe.Ref(), "has_step", step.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if steps := LoadSteps(t.Context(), st, pipe); len(steps) != 1 || steps[0].ID != "s" {
		t.Errorf("its steps are %v", steps)
	}
	if err := st.Unrelate(t.Context(), pipe.Ref(), "has_step", step.Ref()); err != nil {
		t.Fatal(err)
	}
	run, err := NewEngine(st, nil, nil).Run(t.Context(), "p")
	if err != nil || run.StringProp("status") != "passed" || len(ParseStepLogs(run)) != 0 {
		t.Errorf("it ran %v, %v", run.Props, err)
	}
}
