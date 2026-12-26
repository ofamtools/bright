package pipeline

import (
	"context"
)

// paneStays is what a cancelled step gives back when its agent was left alone.
type paneStays struct{ why string }

func (p paneStays) words() string { return p.why }

func (e *Engine) typedInto(paneID string) bool {
	info, ok := e.mux.Get(paneID)
	return ok && info.Alive && info.Typed
}

// endsForNext ends the agent of a step before another one gets the step: two must not work in one
// folder. It says why that was not done.
func (e *Engine) endsForNext(ctx context.Context, w agentWait, onProgress progressFunc) (why string) {
	if e.typedInto(w.paneID) {
		return "Not asked again: somebody typed into " + w.paneID + ", so its agent stays. Close that pane first, and say \"again\" then"
	}
	_, err := e.stopAndWait(ctx, w.paneID, func(status, why string) {
		if onProgress != nil {
			onProgress(status, "", "", "Another agent gets "+w.step.Name+" as soon as the one in "+w.paneID+" is gone"+why, "")
		}
	})
	if err != nil {
		return "Not asked again: " + err.Error()
	}
	return ""
}
