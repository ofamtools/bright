package pipeline

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Pause pauses an active pipeline run cleanly between steps until Resume or Cancel is called.
func (e *Engine) Pause(runID string) bool {
	e.mu.Lock()
	if _, active := e.cancels[runID]; !active {
		e.mu.Unlock()
		return false
	}
	if !e.paused[runID] {
		e.paused[runID] = true
		e.resumeCh[runID] = make(chan struct{})
	}
	e.mu.Unlock()
	e.turns.pause(runID, true)
	if e.store != nil {
		_, _ = e.store.Patch(store.Automatic(domain.WithBackgroundOrigin(context.Background(), "Pipeline")), domain.Ref{Kind: "run", ID: runID}, map[string]any{
			"status":  "paused",
			"summary": "Paused — will hold before next step (press P or run pipeline.resume to continue)",
		})
	}
	return true
}

// Resume wakes a paused pipeline run so execution continues right where it left off.
func (e *Engine) Resume(runID string) bool {
	e.mu.Lock()
	if _, active := e.cancels[runID]; !active || !e.paused[runID] {
		e.mu.Unlock()
		return false
	}
	e.paused[runID] = false
	if ch := e.resumeCh[runID]; ch != nil {
		close(ch)
		delete(e.resumeCh, runID)
	}
	e.mu.Unlock()
	if e.store != nil {
		_, _ = e.store.Patch(store.Automatic(domain.WithBackgroundOrigin(context.Background(), "Pipeline")), domain.Ref{Kind: "run", ID: runID}, map[string]any{
			"status":  "running",
			"summary": "Resumed pipeline run...",
		})
	}
	e.turns.pause(runID, false)
	e.turns.tell(runID)
	return true
}

// IsPaused reports whether runID is currently paused in this engine.
func (e *Engine) IsPaused(runID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.paused[runID]
}

// waitIfPaused blocks cleanly between steps while runID is paused, waking on Resume or ctx cancellation.
func (e *Engine) waitIfPaused(ctx context.Context, runRef domain.Ref, nextStepName string, logs []StepResult) error {
	runID := runRef.ID
	for {
		e.mu.Lock()
		isPaused := e.paused[runID]
		waitCh := e.resumeCh[runID]
		e.mu.Unlock()

		// Also honor an external store patch setting status="paused" (e.g. CLI/daemon cross-process).
		if !isPaused && e.store != nil {
			if rec, err := e.store.Get(ctx, runRef); err == nil && rec.StringProp("status") == "paused" {
				e.mu.Lock()
				if _, active := e.cancels[runID]; active {
					e.paused[runID] = true
					if e.resumeCh[runID] == nil {
						e.resumeCh[runID] = make(chan struct{})
					}
					isPaused = true
					waitCh = e.resumeCh[runID]
				}
				e.mu.Unlock()
			}
		}

		if !isPaused {
			return nil
		}

		if e.IsPaused(runID) {
			e.persistRun(ctx, runRef, "paused", nextStepName, "Paused before "+nextStepName+" — press P or run pipeline.resume to continue", logs)
		}

		// Also listen for external store status transitions back to "running" (cross-process resume).
		storeWake := make(chan struct{}, 1)
		var unsub func()
		if e.store != nil {
			unsub = e.store.Subscribe(func(ev domain.Event) {
				if ev.Ref == runRef {
					select {
					case storeWake <- struct{}{}:
					default:
					}
				}
			})
		}
		ticker := time.NewTicker(250 * time.Millisecond)

		var waitErr error
		resumed := false
		doneWait := false
		for !doneWait {
			select {
			case <-ctx.Done():
				waitErr = ctx.Err()
				doneWait = true
			case <-waitCh:
				resumed = true
				doneWait = true
			case <-storeWake:
				if e.store != nil {
					if rec, err := e.store.Get(ctx, runRef); err == nil && rec.StringProp("status") == "running" {
						e.Resume(runID)
						resumed = true
						doneWait = true
					}
				}
			case <-ticker.C:
				if e.store != nil {
					if rec, err := e.store.Get(ctx, runRef); err == nil && rec.StringProp("status") == "running" {
						e.Resume(runID)
						resumed = true
						doneWait = true
					}
				}
			}
		}
		ticker.Stop()
		if unsub != nil {
			unsub()
		}
		if waitErr != nil {
			return waitErr
		}
		if resumed && !e.IsPaused(runID) {
			return nil
		}
	}
}
