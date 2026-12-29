package pipeline

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// busyPane stands for an agent that works and shows the same text all the time.
type busyPane struct{ mux.Backend }

func (busyPane) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	return mux.PaneInfo{ID: "pane-1", Title: o.Title, Harness: o.Harness, Status: "running", Alive: true}, nil
}
func (busyPane) Get(id string) (mux.PaneInfo, bool) {
	return mux.PaneInfo{ID: id, Status: "running", Alive: true}, true
}
func (busyPane) SnapshotText(string) (string, error) { return "Working", nil }
func (busyPane) Stop(string) error                   { return nil }

func TestAWaitingStepIsSavedOnlyWhenItChanges(t *testing.T) {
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
		"title": "Build", "steps": []map[string]any{{"id": "s1", "name": "Write", "kind": "agent", "harness": "claude", "prompt": "go"}},
	}); err != nil {
		t.Fatal(err)
	}
	saves := make(chan domain.Ref, 1000)
	defer st.Subscribe(func(ev domain.Event) {
		if ev.Ref.Kind == "run" && ev.Kind == "record.updated" {
			saves <- ev.Ref
		}
	})()
	eng := NewEngine(st, busyPane{}, nil)
	done := make(chan domain.Record, 1)
	go func() {
		run, _ := eng.Run(ctx, "p-1")
		done <- run
	}()
	time.Sleep(time.Second)
	started := len(saves)
	time.Sleep(outputEvery)
	if n := len(saves) - started; n != 0 {
		t.Errorf("%d saves while nothing changed", n)
	}
	ref := <-saves
	rec, err := st.Get(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	step := ParseStepLogs(rec)[0]
	if now := step.StartedAt.Add(time.Hour); step.Status != "running" || step.Output != "Working" || step.Took(now) != time.Hour {
		t.Errorf("waiting: %+v", step)
	}
	if !eng.Advance(ref.ID, "ok") {
		t.Fatal("the step does not wait")
	}
	step = ParseStepLogs(<-done)[0]
	if took := step.Took(time.Now().Add(time.Hour)); step.Status != "passed" || took < outputEvery || took > time.Minute {
		t.Errorf("finished after %v: %+v", took, step)
	}
	if old := (StepResult{DurationMs: 1500}); old.Took(time.Now()) != 1500*time.Millisecond {
		t.Error("the duration of an older run is lost")
	}
}
