package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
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

// freshAsks is the status of that record, and freshTold means that the old agent knows it as well.
const freshAsks, freshTold = "fresh", "told"

// makeRoom writes down what the next agent of a step gets to know, and lets the old one go. Without
// that record nothing is stopped: kept says why, and the old one goes on.
func (e *Engine) makeRoom(ctx context.Context, w agentWait, asked *freshAsked, onProgress progressFunc) (kept string, err error) {
	_, err = e.store.Upsert(store.Automatic(ctx), "step_signal", freshRef(w.runID, w.step.ID).ID, map[string]any{
		"title": w.step.Name + ": for a fresh agent", "runId": w.runID, "stepId": w.step.ID, "paneId": w.paneID, "token": w.token,
		"status": freshAsks, "handoff": e.saidLast(ctx, w, asked.words()),
	})
	if err != nil {
		e.forgetFresh(ctx, w.runID, w.step.ID)
		return "No fresh agent: " + err.Error(), nil
	}
	return "", e.letGo(ctx, w, onProgress)
}

// letGo returns when the agent that had a step is out of the way. That can take long, and a restart can
// come in between: then it goes on here.
func (e *Engine) letGo(ctx context.Context, w agentWait, onProgress progressFunc) error {
	if w.guest {
		return e.guestLeaves(ctx, w, onProgress)
	}
	still, err := e.stopAndWait(ctx, w.paneID, func(status, why string) {
		if onProgress != nil {
			onProgress(status, "", "", "A fresh agent gets "+w.step.Name+" as soon as the one in "+w.paneID+" is gone"+why, "")
		}
	})
	if err != nil || len(still) == 0 {
		return err
	}
	rec, _ := freshOf(ctx, e.store, w.runID, w.step.ID)
	text := rec.StringProp("handoff") + "\n\nIt started these programs, and they still run. Before you change anything, see whether they work in this folder:\n  " + strings.Join(still, "\n  ")
	_, err = e.store.Patch(store.Automatic(ctx), rec.Ref(), map[string]any{"handoff": text})
	return err
}

// leaver is a Backend that knows more than whether a pane is alive.
type leaver interface {
	Gone(paneID string) bool
	Offspring(paneID string) []mux.Program
	StillRun(some []mux.Program) []mux.Program
}

func (e *Engine) paneGone(paneID string) bool {
	if info, ok := e.mux.Get(paneID); ok && info.Alive {
		return false
	}
	knows, ok := e.mux.(leaver)
	return !ok || knows.Gone(paneID)
}

// stopAndWait ends an agent, and returns when it is gone: two must not work in one folder. However
// long that takes, it waits and says so. still are the programs that the agent started and that go on.
func (e *Engine) stopAndWait(ctx context.Context, paneID string, say func(status, why string)) (still []string, err error) {
	knows, asks := e.mux.(leaver)
	var started []mux.Program
	if asks {
		started = knows.Offspring(paneID)
	}
	say("running", "")
	look := time.NewTicker(50 * time.Millisecond)
	defer look.Stop()
	for stopped := (time.Time{}); !e.paneGone(paneID); {
		if time.Since(stopped) > goneWithin {
			serr := e.mux.Stop(paneID)
			if !stopped.IsZero() || serr != nil {
				why := ". It was stopped and does not end. Mabuchii tries again and again · x stops the run"
				if serr != nil {
					why = ". It cannot be stopped: " + serr.Error() + ". Mabuchii tries again and again · x stops the run"
				}
				say("needs_input", why)
			}
			stopped = time.Now()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-look.C:
		}
	}
	if asks {
		for _, p := range knows.StillRun(started) {
			still = append(still, p.String())
		}
	}
	return still, nil
}

// quietFor is how long the agent of a person has to be out of its turn before it counts as done with a
// step: the turn in which it reads that it is to leave it begins a moment after the text is there.
const quietFor = time.Second

// guestLeaves waits for the agent in the pane of a person. It is not stopped: it is told, and has ended
// its turn before anybody else begins.
func (e *Engine) guestLeaves(ctx context.Context, w agentWait, onProgress progressFunc) error {
	say := func(why string) {
		if onProgress != nil {
			onProgress("running", "", "", "A fresh agent gets "+w.step.Name+" as soon as the agent in "+w.paneID+" "+why+". That pane is yours, so it is not stopped", "")
		}
	}
	if e.neverRead(ctx, w) {
		return nil
	}
	rec, _ := freshOf(ctx, e.store, w.runID, w.step.ID)
	run := cmp.Or(rec.StringProp("runId"), w.runID) // as it was called when the agent got the step
	text := fmt.Sprintf("The step %q of the run %s went to another agent. Do not go on with it, and change nothing more in its folder.", w.step.Name, run)
	var err error
	if rec.StringProp("status") != freshTold {
		if _, err = e.sendToPane(ctx, w.paneID, text); err != nil {
			say("has ended its turn. It could not be told: " + err.Error())
		}
		if rec.ID != "" {
			_, _ = e.store.Patch(store.Automatic(ctx), rec.Ref(), map[string]any{"status": freshTold})
		}
	}
	if err == nil {
		say("has read that and ended its turn")
	}
	look := time.NewTicker(100 * time.Millisecond)
	defer look.Stop()
	quiet := time.Now()
	for {
		info, ok := e.mux.Get(w.paneID)
		if !ok || !info.Alive {
			return nil
		}
		if e.inTurn(info) || len(e.waitingFor(ctx, w.paneID, run)) > 0 {
			quiet = time.Now()
		}
		if time.Since(quiet) >= quietFor {
			return nil
		}
		select {
		case <-ctx.Done():
			for _, id := range e.waitingFor(context.WithoutCancel(ctx), w.paneID, run) {
				e.takeBack(ctx, id)
			}
			return ctx.Err()
		case <-look.C:
		}
	}
}

// neverRead takes the prompt of a step back, if it still waits to go into the pane. Then its agent
// knows nothing of the step.
func (e *Engine) neverRead(ctx context.Context, w agentWait) bool {
	waits := e.waitingFor(ctx, w.paneID, w.token)
	for _, id := range waits {
		e.takeBack(ctx, id)
	}
	return len(waits) > 0 && len(e.waitingFor(ctx, w.paneID, w.token)) == 0 && !e.wasSent(ctx, waits)
}

func (e *Engine) wasSent(ctx context.Context, messages []string) bool {
	for _, id := range messages {
		if rec, err := e.store.Get(ctx, domain.Ref{Kind: "message", ID: id}); err != nil || rec.StringProp("state") == domain.MessageSent {
			return true
		}
	}
	return false
}

// waitingFor are the messages with a word in them that did not go into a pane yet.
func (e *Engine) waitingFor(ctx context.Context, paneID, word string) (ids []string) {
	all, _ := e.store.List(ctx, domain.Query{Kind: "message", Filters: map[string]string{"paneId": paneID}})
	for _, m := range all {
		if state := m.StringProp("state"); (state == domain.MessageWaiting || state == domain.MessageApproved) && strings.Contains(m.StringProp("text"), word) {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

// inTurn believes the program of the agent, if it says when a turn is over.
func (e *Engine) inTurn(info mux.PaneInfo) bool {
	if knows, ok := e.mux.(interface{ Ready(paneID string) bool }); ok {
		return !knows.Ready(info.ID)
	}
	return info.Status == "running" || info.Status == "needs_input"
}

// saidLast is what an agent said about its step, for the one that takes its place.
func (e *Engine) saidLast(ctx context.Context, w agentWait, note string) string {
	left := " and was stopped"
	if w.guest {
		left = ", and was told to leave it to you"
	}
	text := "Another agent (" + w.harness + ", pane " + w.paneID + ") had this step before you" + left + ". Look first at what is in the folder already, also at what is not committed (git status, git diff)."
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

// freshOf is that record for a step, under any ID that the run had.
func freshOf(ctx context.Context, st *store.Store, runID, stepID string) (domain.Record, bool) {
	ids := []string{runID} // the record of the run can be gone
	runs, _ := st.RunAndBefore(ctx, runID)
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	for _, id := range ids {
		if rec, err := st.Get(ctx, freshRef(id, stepID)); err == nil {
			return rec, true
		}
	}
	return domain.Record{}, false
}

// forFresh is what a fresh agent of a step gets to know, if the step was taken from another one.
func (e *Engine) forFresh(ctx context.Context, runID, stepID string) string {
	if e.store == nil {
		return ""
	}
	rec, _ := freshOf(ctx, e.store, runID, stepID)
	return rec.StringProp("handoff")
}

// forgetFresh is for a step that has ended. When it comes again, another handoff counts.
func (e *Engine) forgetFresh(ctx context.Context, runID, stepID string) {
	if e.store == nil {
		return
	}
	ctx = store.Automatic(context.WithoutCancel(ctx))
	for rec, ok := freshOf(ctx, e.store, runID, stepID); ok; rec, ok = freshOf(ctx, e.store, runID, stepID) {
		if e.store.Delete(ctx, rec.Ref()) != nil {
			return
		}
	}
}
