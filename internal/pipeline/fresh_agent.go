package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// goneWithin is how long an agent that is stopped may take to be gone.
const goneWithin = 10 * time.Second

// freshAsked ends the wait for an agent whose step goes to a fresh one.
type freshAsked struct{ note string }

func (f *freshAsked) Error() string { return "a fresh agent gets the step" }
func (f *freshAsked) words() string { return f.note }

// freshCalls are the steps that wait for an agent, by run and step, and take the word that a fresh
// one gets them.
type freshCalls struct{ to map[string]chan string }

func newFreshCalls() *freshCalls { return &freshCalls{to: map[string]chan string{}} }

func (f *freshCalls) open(id string) chan string {
	f.to[id] = make(chan string, 1)
	return f.to[id]
}

func (f *freshCalls) close(id string) { delete(f.to, id) }

func (f *freshCalls) say(id, note string) bool {
	select {
	case f.to[id] <- note: // never for one that is not there
		return true
	default:
		return false
	}
}

// FreshAgent takes a step from its agent and starts the step again with a new one, which gets what
// the old one said last, and the note.
func (e *Engine) FreshAgent(runID, stepID, note string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.fresh.say(StepSignalID(runID, stepID), strings.TrimSpace(note)) {
		return fmt.Errorf("no agent has the step %s of the run %s now", stepID, runID)
	}
	return nil
}

// hearsOfFresh is the word that a fresh agent gets this step, until done.
func (e *Engine) hearsOfFresh(runID, stepID string) (word <-chan string, done func()) {
	id := StepSignalID(runID, stepID)
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.fresh.open(id), func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.fresh.close(id)
	}
}

// freshRef is the record with what a fresh agent of a step gets to know. It stays until the step
// ends, also while the program of the agent is off limits.
func freshRef(runID, stepID string) domain.Ref {
	return domain.Ref{Kind: "step_signal", ID: StepSignalID(runID, stepID) + ":fresh"}
}

// makeRoom stops the agent that has a step and writes down what the next one gets to know. The pane
// of a person stays open, and its agent is told.
func (e *Engine) makeRoom(ctx context.Context, w agentWait, asked *freshAsked, onProgress progressFunc) error {
	if onProgress != nil {
		onProgress("running", "", "", "A fresh agent gets "+w.step.Name+", as soon as the one in "+w.paneID+" is gone", "")
	}
	_, err := e.store.Upsert(store.Automatic(ctx), "step_signal", freshRef(w.runID, w.step.ID).ID, map[string]any{
		"title": w.step.Name + ": for a fresh agent", "runId": w.runID, "stepId": w.step.ID, "paneId": w.paneID, "status": "fresh",
		"handoff": e.saidLast(ctx, w, asked.words()),
	})
	if err != nil {
		return err
	}
	if w.guest {
		_, err = e.sendToPane(ctx, w.paneID, fmt.Sprintf("The step %q went to another agent. Do not go on with it, and change nothing more in its folder.", w.step.Name))
		return err
	}
	return e.stopAndWait(ctx, w.paneID)
}

// stopAndWait ends an agent, and returns when it is gone: two must not work in one folder.
func (e *Engine) stopAndWait(ctx context.Context, paneID string) error {
	gone := func() bool { info, ok := e.mux.Get(paneID); return !ok || !info.Alive }
	if gone() {
		return nil
	}
	if err := e.mux.Stop(paneID); err != nil && !gone() {
		return fmt.Errorf("the agent in %s could not be stopped, so no fresh one was started: %w", paneID, err)
	}
	for limit := time.Now().Add(goneWithin); !gone(); {
		if time.Now().After(limit) {
			return errors.New("the agent in " + paneID + " did not end, so no fresh one was started")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

// saidLast is what an agent said about its step, for the one that takes its place.
func (e *Engine) saidLast(ctx context.Context, w agentWait, note string) string {
	text := "Another agent (" + w.harness + ", pane " + w.paneID + ") had this step before you and was stopped. Look first at what is in the folder already, also at what is not committed (git status, git diff)."
	if note != "" {
		text += "\n\nThe owner says to you:\n" + inOwnWords(note)
	}
	past, _ := e.store.CheckInsOf(ctx, w.token)
	var said []string
	for _, rec := range past {
		if rec.StringProp("state") != domain.CheckInAnswered {
			continue
		}
		at := domain.CheckInTime(rec, "answeredAt").Local().Format("15:04")
		one := "At " + at + " it did: " + rec.StringProp("doing")
		if rec.BoolProp("stuck") {
			one = "At " + at + " it was stuck. It did: " + rec.StringProp("doing")
		}
		for _, part := range [][2]string{{"holdup", "What held it up: "}, {"left", "Still to do: "}} {
			if v := rec.StringProp(part[0]); v != "" {
				one += "\n" + part[1] + v
			}
		}
		said = append(said, one)
	}
	const last = 3
	if len(said) == 0 {
		return text + "\n\nIt said nothing about how far it was."
	}
	return text + "\n\nWhat it said last:\n" + strings.Join(said[max(0, len(said)-last):], "\n\n")
}

// forFresh is what a fresh agent of a step gets to know, if the step was taken from another one.
func (e *Engine) forFresh(ctx context.Context, runID, stepID string) string {
	if e.store == nil {
		return ""
	}
	rec, err := e.store.Get(ctx, freshRef(runID, stepID))
	if err != nil {
		return ""
	}
	return rec.StringProp("handoff")
}

// forgetFresh is for a step that has ended. When it comes again, another handoff counts.
func (e *Engine) forgetFresh(ctx context.Context, runID, stepID string) {
	if e.store != nil && e.forFresh(ctx, runID, stepID) != "" {
		_ = e.store.Delete(store.Automatic(context.WithoutCancel(ctx)), freshRef(runID, stepID))
	}
}
