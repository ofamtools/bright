package pipeline

import (
	"context"
	"errors"
	"time"

	"bright/internal/domain"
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
		if onProgress != nil {
			onProgress("needs_input", "", "", waitingText(again), err.Error())
		}
		passed, werr := e.waitUntilAllowed(ctx, before, again, advanceCh)
		if werr != nil {
			return "", err.Error(), werr
		}
		if passed {
			text := "Passed over: " + err.Error()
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
// that ran partly does not run again by itself.
func (e *Engine) waitUntilAllowed(ctx context.Context, before domain.OffLimits, again bool, advanceCh <-chan string) (passed bool, err error) {
	tick := time.NewTicker(allowedLook)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-advanceCh:
			return true, nil
		case <-tick.C:
			now, err := e.store.OffLimits(ctx)
			if again && err == nil && !now.Same(before) {
				return false, nil
			}
		}
	}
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
