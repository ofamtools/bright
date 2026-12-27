package pipeline

import (
	"maps"
	"slices"
)

// AtWork are the IDs of the runs that have their turn. Those that wait for it are not among them.
func (e *Engine) AtWork() []string { return e.turns.atWork() }

// WaitsOnlyFor are the pipelines whose end the waiting run of a pipeline wants, if it waits for
// nothing else (RunRequest.After).
func (e *Engine) WaitsOnlyFor(pipelineID string) []string { return e.turns.waitsOnlyFor(pipelineID) }

func (t *turn) waitOnlyFor(pipelineIDs []string) { t.after = pipelineIDs }

func (t *turn) only() []string { return t.after }

// isAfter reports whether the turn comes after the runs of a pipeline that are at work, and before
// those that wait. A paused one lets them go first.
func (t *turn) isAfter(pipelineID string) bool {
	return slices.Contains(t.after, pipelineID) && !t.staysOut()
}

func (k *turnKeeper) atWork() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Sorted(maps.Keys(k.working))
}

func (k *turnKeeper) waitsOnlyFor(pipelineID string) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if i := k.waitingOf(pipelineID); i >= 0 {
		return k.waiting[i].only()
	}
	return nil
}

// waitOnlyFor lets a run that waits begin as soon as no run of these pipelines is at work.
func (k *turnKeeper) waitOnlyFor(runID string, pipelineIDs []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, t := range k.waiting {
		if t.run() == runID {
			t.waitOnlyFor(pipelineIDs)
		}
	}
	k.grant()
}
