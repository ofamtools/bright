package pipeline

// Advance gives the word of a person to the step that waits for it: a gate, or a step of an agent.
// It is false when no step of the run waits for one, so that no yes is kept for a later step.
func (e *Engine) Advance(runID, note string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch, ok := e.advancers[runID]
	if !ok || !e.listens[ch] {
		return false
	}
	select {
	case ch <- note:
		return true
	default:
		return false
	}
}

// hears lets a step take the word of a person, until deaf. It comes before the step says that it waits.
func (e *Engine) hears(advanceCh <-chan string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.listens[advanceCh] {
		forget(advanceCh)
		e.listens[advanceCh] = true
	}
}

func (e *Engine) deaf(advanceCh <-chan string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.listens, advanceCh)
	forget(advanceCh)
}

// forget takes away a word that nobody took.
func forget(advanceCh <-chan string) {
	select {
	case <-advanceCh:
	default:
	}
}
