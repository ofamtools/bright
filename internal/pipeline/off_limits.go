package pipeline

import (
	"context"
	"errors"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// allowedLook is how often a step that waits looks whether its program is allowed again.
const allowedLook = time.Second

type progressFunc = func(stepStatus, paneID, token, summary, output string)

// executeWhenAllowed runs a step. When something in it is off limits on this machine, the step
// did not fail: it waits, says why, and starts by itself once the list allows it. An advance
// goes on past the step without starting anything.
func (e *Engine) executeWhenAllowed(ctx context.Context, step StepSpec, pipeTitle, lastOutput string, handoff stepHandoff, advanceCh <-chan string, onProgress progressFunc) (any, string, error) {
	for {
		before, _ := e.store.OffLimits(ctx) // before the step, so that no change is missed
		data, out, err := e.executeStep(ctx, step, pipeTitle, lastOutput, handoff, advanceCh, onProgress)
		if !domain.IsOffLimits(err) {
			return data, out, err
		}
		var begun *partlyRun
		again := !errors.As(err, &begun)
		e.hears(advanceCh)
		if onProgress != nil {
			onProgress("needs_input", "", "", waitingText(again), err.Error())
		}
		over, werr := e.waitUntilAllowed(ctx, step, before, again, advanceCh)
		e.deaf(advanceCh)
		if werr != nil {
			return "", err.Error(), werr
		}
		if over != nil {
			text := "Passed over: " + err.Error()
			if over.Answer != "" { // the steps after it ask for the fields
				return over.fields(), over.text(text), nil
			}
			return text, text, nil
		}
		if onProgress != nil {
			onProgress("running", "", "", "Running "+step.Name, "")
		}
	}
}

func waitingText(again bool) string {
	if again {
		return "Waiting: off limits on this machine. Starts by itself when allowed (a go on without this step · x cancel)"
	}
	return "Waiting: off limits on this machine, after a part of this step ran (a go on without the rest · x cancel)"
}

// waitUntilAllowed ends when the list changed, or when the person goes on past the step. A step
// that ran partly does not run again by itself. over is what the person said, or nil.
func (e *Engine) waitUntilAllowed(ctx context.Context, step StepSpec, before domain.OffLimits, again bool, advanceCh <-chan string) (over *stepSaid, err error) {
	tick := time.NewTicker(allowedLook)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case note := <-advanceCh:
			if said, ok := saidOver(step, note); ok {
				return &said, nil
			}
		case <-tick.C:
			now, err := e.store.OffLimits(ctx)
			if again && err == nil && !now.Same(before) {
				return nil, nil
			}
		}
	}
}

// saidOver is with which answer a person goes on past a step. A note has to name one when the step
// has several that go on.
func saidOver(step StepSpec, note string) (stepSaid, bool) {
	if len(step.Answers) > 0 {
		return personSays(step, note)
	}
	said := stepSaid{Person: true}
	if step.Handoff {
		said.Answer, said.Handoff = saidPassed, strings.TrimSpace(note)
	}
	return said, true
}

// partlyRun is a start that the list blocked after earlier steps of the same action ran.
type partlyRun struct{ err error }

func (p *partlyRun) Error() string { return p.err.Error() }
func (p *partlyRun) Unwrap() error { return p.err }

// afterOthers marks what was blocked at a later step of a sequence.
func afterOthers(index int, err error) error {
	if index > 0 && domain.IsOffLimits(err) {
		return &partlyRun{err}
	}
	return err
}

// startGate asks whether a program may start. Without one nothing starts.
type startGate func(ctx context.Context, start domain.ProgramStart) error

func (g startGate) mayStart(ctx context.Context, start domain.ProgramStart) error {
	if g == nil {
		return errors.New("nothing was started: nobody asked whether this program is off limits")
	}
	return g(ctx, start)
}
