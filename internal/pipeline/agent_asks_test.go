package pipeline

import (
	"strings"
	"testing"

	"bright/internal/mux"
)

// asker is an agent whose program shows a question of its own before it begins.
type asker struct {
	*crew
	answered bool
}

func (a *asker) Get(id string) (mux.PaneInfo, bool) {
	info, ok := a.crew.Get(id)
	if a.Asking(id) {
		info.Status = "needs_input"
	}
	return info, ok
}

func (a *asker) Asking(string) (asks bool) { a.let(func() { asks = !a.answered }); return asks }

func TestAProgramThatAsksHasNotStopped(t *testing.T) {
	a := &asker{crew: newCrew(t, map[string]any{"harness": "codex", "answers": map[string]any{"accept": map[string]any{"go": "on"}}})}
	e := NewEngine(a.st, a, nil)
	done := make(chan struct{})
	go func() { defer close(done); _, _ = e.Run(t.Context(), "laundry") }()
	a.until("the run says that it asks", func() bool {
		return a.says() == "needs_input: codex (pane-1) asks you something in its pane: v opens it"
	})
	a.let(func() { a.answered = true })
	a.until("the step goes on", func() bool { return strings.HasPrefix(a.says(), "running: codex works in pane-1") })
	run, step := a.log()
	if _, err := a.st.Upsert(t.Context(), "step_signal", StepSignalID(run.ID, step.ID), map[string]any{
		"title": "accept", "runId": run.ID, "stepId": step.ID, "paneId": step.PaneID, "token": step.Token, "answer": "accept",
	}); err != nil {
		t.Fatal(err)
	}
	<-done
	if _, step := a.log(); step.Status != "passed" {
		t.Errorf("the step ended as %s", step.Status)
	}
}
