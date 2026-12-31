package pipeline

import (
	"context"
	"errors"
	"time"
)

// ErrStopped says that Mabuchii stops now. A run that was going on is left as it is.
var ErrStopped = errors.New("the pipeline engine has stopped")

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
	e.ended[runID] = make(chan struct{})
	e.advancers[runID] = advance
	e.paused[runID] = false
	if e.stopping {
		cancel(ErrStopped)
	}
	return runCtx, func() { cancel(nil) }
}

// leave ends the following of a run and wakes who waits for it.
func (e *Engine) leave(p *preparedRun) {
	p.cancelRun()
	e.turns.leave(p.run.ID)
	p.unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	id := p.run.ID
	delete(e.cancels, id)
	delete(e.advancers, id)
	delete(e.paused, id)
	if ch := e.resumeCh[id]; ch != nil {
		close(ch)
		delete(e.resumeCh, id)
	}
	if ch := e.ended[id]; ch != nil {
		close(ch)
		delete(e.ended, id)
	}
}

// left says that the engine stopped during a run. The run was not cancelled: its record stays
// as it is, and so does the pane of its agent, which lives on through an upgrade.
func left(ctx context.Context) bool { return errors.Is(context.Cause(ctx), ErrStopped) }

// Stop leaves all runs and waits until they write nothing any more, but only so long. It
// returns false if a run takes longer.
func (e *Engine) Stop(limit time.Duration) bool {
	e.mu.Lock()
	if !e.stopping {
		close(e.quit)
	}
	e.stopping = true
	for _, cancel := range e.cancels {
		cancel(ErrStopped)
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
