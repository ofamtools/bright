package domain

import (
	"reflect"
	"testing"
)

func TestStepFieldsAreReadFromARecord(t *testing.T) {
	answers := map[string]any{"dirty": map[string]any{"go": "back", "to": "wash", "needsReason": true, "times": 2, "then": "decide", "skip": []any{"dry"}}}
	want := StepFields{
		Answers: map[string]StepAnswer{"dirty": {Go: AnswerBack, To: "wash", NeedsReason: true, Times: 2, Then: "decide", Skip: []string{"dry"}}},
		NotBy:   []string{"wash"}, Remember: RememberCommit, OnlyWhenSent: true, PaneID: "pane-1", CleanEnv: true,
		Handoff: true, Model: "small", WhenDone: WhenDoneStop,
	}
	for name, props := range map[string]map[string]any{
		"values": {"answers": answers, "notBy": []any{"wash"}},
		"text":   {"answers": `{"dirty":{"go":"back","to":"wash","needsReason":true,"times":2,"then":"decide","skip":["dry"]}}`, "notBy": `["wash"]`},
	} {
		props["remember"], props["onlyWhenSent"], props["paneId"], props["cleanEnv"] = "commit", true, "pane-1", true
		props["handoff"], props["model"], props["whenDone"] = true, "small", "stop"
		if got := ReadStepFields(Record{Props: props}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
	if got := ReadPipelineFields(Record{}); !reflect.DeepEqual(got, PipelineFields{Runs: RunsAny, AfterRestart: RestartLeave}) {
		t.Errorf("a pipeline without the fields runs as %+v", got)
	}
}
