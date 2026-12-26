package pipeline

import (
	"context"
	"errors"
	"time"
)

var errStopped = errors.New("the pipeline engine has stopped")

// begin counts a run until end. After Stop no run begins.
func (e *Engine) begin() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopping {
		return false
	}
	e.runs.Add(1)
	return true
}

func (e *Engine) end() { e.runs.Done() }

// track follows a run, so that it can be cancelled, and leaves it when the engine stops.
func (e *Engine) track(ctx context.Context, runID string, advance chan string) (context.Context, context.CancelFunc) {
	runCtx, cancel := context.WithCancelCause(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cancels[runID] = cancel
	e.advancers[runID] = advance
	e.paused[runID] = false
	if e.stopping {
		cancel(errStopped)
	}
	return runCtx, func() { cancel(nil) }
}

// left says that the engine stopped during a run. The run was not cancelled: its record stays
// as it is, and so does the pane of its agent, which lives on through an upgrade.
func left(ctx context.Context) bool { return errors.Is(context.Cause(ctx), errStopped) }

// Stop leaves all runs and waits until they write nothing any more, but only so long. It
// returns false if a run takes longer.
func (e *Engine) Stop(limit time.Duration) bool {
	e.mu.Lock()
	e.stopping = true
	for _, cancel := range e.cancels {
		cancel(errStopped)
	}
	e.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		e.runs.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return true
	case <-time.After(limit):
		return false
	}
}
