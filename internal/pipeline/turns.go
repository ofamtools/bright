package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"bright/internal/domain"
	"bright/internal/store"
)

// turnKeeper says which runs are at work and which wait, as the field runs of their pipelines
// wants it: any, one of this pipeline at a time, or alone without any other run.
type turnKeeper struct {
	mu      sync.Mutex
	working map[string]*turn // by the ID of the run
	waiting []*turn          // in the order in which they came
	calls   map[string][]string
}

// turn is one run in it.
type turn struct {
	runID, pipelineID string
	title             string
	runs              string        // the field of the pipeline
	asks              string        // its task and values
	begin             chan struct{} // closed when it may begin
	news              chan struct{} // it waits for others than before
	waitsFor          string
}

func newTurnKeeper() *turnKeeper {
	return &turnKeeper{working: map[string]*turn{}, calls: map[string][]string{}}
}

func newTurn(p *preparedRun) *turn {
	return &turn{
		runID: p.run.ID, pipelineID: p.pipe.ID, title: p.run.Title(),
		runs: domain.ReadPipelineFields(p.pipe).Runs, asks: whatIsAsked(p.taskID, p.values),
		begin: make(chan struct{}), news: make(chan struct{}, 1),
	}
}

func whatIsAsked(taskID string, values map[string]any) string {
	raw, _ := json.Marshal([]any{taskID, values}) // the names come in order
	return string(raw)
}

// enter lets a run begin or puts it at the end of those that wait. Of a pipeline that does not run
// any number at a time only one waits: older is the one that it takes the place of.
func (k *turnKeeper) enter(t *turn) (older string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if i := k.waitingOf(t.pipelineID); t.runs != domain.RunsAny && i >= 0 {
		older = k.waiting[i].runID
		k.waiting = slices.Delete(k.waiting, i, i+1)
	}
	k.waiting = append(k.waiting, t)
	k.grant()
	return older
}

// sameWaits is the run of a pipeline that waits and would do the same.
func (k *turnKeeper) sameWaits(pipelineID, runs, asks string) (runID string, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := k.waitingOf(pipelineID)
	if runs == domain.RunsAny || i < 0 || k.waiting[i].asks != asks {
		return "", false
	}
	return k.waiting[i].runID, true
}

func (k *turnKeeper) waitingOf(pipelineID string) int {
	return slices.IndexFunc(k.waiting, func(t *turn) bool { return t.pipelineID == pipelineID && t.runs != domain.RunsAny })
}

// leave ends the turn of a run.
func (k *turnKeeper) leave(runID string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.working, runID)
	k.waiting = slices.DeleteFunc(k.waiting, func(t *turn) bool { return t.runID == runID })
	k.grant()
}

// call notes that a step of one run waits for the end of another one, until done.
func (k *turnKeeper) call(from, to string) (done func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls[from] = append(k.calls[from], to)
	k.grant()
	return func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		if i := slices.Index(k.calls[from], to); i >= 0 {
			k.calls[from] = slices.Delete(k.calls[from], i, i+1)
		}
		if len(k.calls[from]) == 0 {
			delete(k.calls, from)
		}
		k.grant()
	}
}

// tell makes a run that waits say again what it waits for.
func (k *turnKeeper) tell(runID string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, t := range k.waiting {
		if t.runID == runID {
			t.isNews()
		}
	}
}

func (k *turnKeeper) reasonOf(t *turn) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return t.waitsFor
}

// grant lets all begin that may.
func (k *turnKeeper) grant() {
	for i := 0; i < len(k.waiting); {
		t := k.waiting[i]
		others := k.inTheWay(t)
		if len(others) == 0 {
			k.waiting = slices.Delete(k.waiting, i, i+1)
			k.working[t.runID] = t
			close(t.begin)
			i = 0 // it changes who is in the way of the others
			continue
		}
		if why := "Waits until " + strings.Join(others, " and ") + " is done"; why != t.waitsFor {
			t.waitsFor = why
			t.isNews()
		}
		i++
	}
}

// inTheWay are the runs that have to end before this one begins.
func (k *turnKeeper) inTheWay(t *turn) (titles []string) {
	for _, w := range k.working {
		together := w.runs != domain.RunsAlone && t.runs != domain.RunsAlone && (t.runs != domain.RunsOne || w.pipelineID != t.pipelineID)
		if !together && !k.standsStill(w.runID, map[string]bool{}) {
			titles = append(titles, fmt.Sprintf("%q", w.title))
		}
	}
	slices.Sort(titles)
	return titles
}

// standsStill is true for a run whose step waits for a run that waits for its turn. It is not at
// work, and to wait for it would be to wait for ever.
func (k *turnKeeper) standsStill(runID string, seen map[string]bool) bool {
	seen[runID] = true
	return slices.ContainsFunc(k.calls[runID], func(to string) bool {
		waits := slices.ContainsFunc(k.waiting, func(t *turn) bool { return t.runID == to })
		return waits || !seen[to] && k.standsStill(to, seen)
	})
}

func (t *turn) isNews() {
	select {
	case t.news <- struct{}{}:
	default:
	}
}

// tookItsPlace is why a run that waited is cancelled: a newer one waits now.
type tookItsPlace struct{ runID string }

func (t tookItsPlace) Error() string {
	return "It never began: the newer run " + t.runID + " waits in its place"
}

// waitForTurn returns when the run may begin, or with why it never will.
func (e *Engine) waitForTurn(ctx context.Context, p *preparedRun) error {
	say := func(props map[string]any) {
		if !e.IsPaused(p.run.ID) { // then it says that
			_, _ = e.store.Patch(store.Automatic(context.WithoutCancel(ctx)), p.run.Ref(), props)
		}
	}
	for waited := p.run.StringProp("status") == "queued"; ; waited = true {
		select {
		case <-p.turn.begin:
			if waited {
				say(map[string]any{"status": "running", "summary": "Running deterministic & AI steps..."})
			}
			return context.Cause(p.runContext)
		default:
		}
		select {
		case <-p.turn.begin:
		case <-p.turn.news:
			say(map[string]any{"status": "queued", "summary": e.turns.reasonOf(p.turn)})
		case <-p.runContext.Done():
			return context.Cause(p.runContext)
		}
	}
}

// neverBegan ends a run whose turn did not come. A stop of Bright leaves it.
func (e *Engine) neverBegan(ctx context.Context, p *preparedRun, why error) (domain.Record, error) {
	if left(p.runContext) {
		return p.run, ErrStopped
	}
	summary := "Cancelled before it began"
	if newer, ok := why.(tookItsPlace); ok {
		summary = newer.Error()
	}
	ctx = store.Automatic(context.WithoutCancel(ctx))
	if pipe, err := e.store.Get(ctx, p.pipe.Ref()); err == nil && pipe.StringProp("lastRunId") == p.run.ID {
		_, _ = e.store.Patch(ctx, pipe.Ref(), map[string]any{"status": "cancelled"})
	}
	return e.store.Patch(ctx, p.run.Ref(), map[string]any{"status": "cancelled", "currentStep": "", "summary": summary})
}
