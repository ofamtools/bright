package pipeline

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
)

// resting is an agent that ends its turn when the test says so.
type resting struct {
	*crew
	rests bool
}

func (r *resting) Get(id string) (mux.PaneInfo, bool) {
	info, ok := r.crew.Get(id)
	r.let(func() {
		if r.rests {
			info.Status = "idle"
		}
	})
	return info, ok
}

func (r *resting) hook(ex *signals.Extractor, event map[string]any) {
	r.Helper()
	event["harness"], event["paneId"], event["session_id"] = "claude", "pane-1", "s1"
	raw, _ := json.Marshal(event)
	ev, err := signals.ParseHookPayload(raw)
	if err != nil {
		r.Fatal(err)
	}
	ex.IngestHook(context.Background(), ev)
}

// restingStep runs a step whose agent was seen at work and has a turn. stop ends that turn, with the
// background work that still runs.
func restingStep(t *testing.T, silent time.Duration) (r *resting, stop func(tasks ...any)) {
	was := silentFor
	silentFor = silent
	r = &resting{crew: newCrew(t, nil)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = NewEngine(r.st, r, nil).Run(ctx, "laundry") }()
	t.Cleanup(func() { cancel(); <-done; silentFor = was })
	r.until("the step has an agent", func() bool { _, step := r.log(); return step.PaneID != "" })
	time.Sleep(700 * time.Millisecond) // it is seen at work

	ex := signals.NewExtractor(r.st)
	r.hook(ex, map[string]any{"hook_event_name": "UserPromptSubmit", "prompt_id": "a", "prompt": "Wash it"})
	return r, func(tasks ...any) {
		r.hook(ex, map[string]any{"hook_event_name": "Stop", "prompt_id": "a", "last_assistant_message": "The test runs.", "background_tasks": append([]any{}, tasks...)})
	}
}

const waitsForWork = "running: claude waits for its background work, which still runs"

func TestAnAgentWhoseBackgroundWorkRunsIsAtWork(t *testing.T) {
	r, stop := restingStep(t, 300*time.Millisecond)
	stop(map[string]any{"id": "test"})
	r.let(func() { r.rests = true })
	r.until("the step says why it waits", func() bool { return r.says() == waitsForWork })
	time.Sleep(backgroundEvery + time.Second)
	if says := r.says(); !strings.HasPrefix(says, "running: ") {
		t.Errorf("the background work still runs: %s", says)
	}
	stop()
	r.until("the owner is called", func() bool { return strings.HasPrefix(r.says(), "needs_input: ") })
}

// The work ends before the agent was silent for long, and the agent is never seen at work in between.
func TestShortBackgroundWorkGivesTheAgentItsTimeToGoOn(t *testing.T) {
	r, stop := restingStep(t, 3*time.Second)
	stop(map[string]any{"id": "test"})
	r.let(func() { r.rests = true })
	r.until("the step says why it waits", func() bool { return r.says() == waitsForWork })
	time.Sleep(time.Second)
	stop()
	over := time.Now()
	r.until("the owner is called", func() bool { return strings.HasPrefix(r.says(), "needs_input: ") })
	if had := time.Since(over); had < silentFor {
		t.Errorf("the agent had only %s to go on after its work was over", had)
	}
}

func TestOnlyAStoppedAgentThatSaysSoWaitsForBackgroundWork(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.RFC3339Nano) }
	for name, c := range map[string]struct {
		props map[string]any
		want  bool
	}{
		"background work":         {map[string]any{"hookOpen": true, "stoppedAt": ago(50 * time.Minute)}, true},
		"with an earlier message": {map[string]any{"hookOpen": true, "textState": "whole", "wholeAt": ago(time.Minute)}, true},
		"a server for ever":       {map[string]any{"hookOpen": true, "stoppedAt": ago(61 * time.Minute)}, false},
		"it does not say so":      {map[string]any{"hookOpen": false, "stoppedAt": ago(time.Minute)}, false},
		"it went on":              {map[string]any{"hookOpen": true, "textState": "open", "wholeAt": ago(time.Minute)}, false},
		"it failed":               {map[string]any{"hookOpen": true, "stoppedAt": ago(time.Minute), "status": "failed"}, false},
	} {
		if got := domain.TurnWaitsForBackground(domain.Record{Kind: "turn", Props: c.props}, now); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
