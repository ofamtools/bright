package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// turnKeeper says which runs are at work and which wait, as the field runs of their pipelines
// wants it: any, one of this pipeline at a time, or alone without any other run. One that wants to be
// alone holds up nobody while it waits. It takes the first moment when nothing else is at work, also
// before those that came earlier, because with steady work such a moment is rare.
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
	about             string        // its values, for people
	runs              string        // the field of the pipeline
	asks              string        // its task and values
	begin             chan struct{} // closed when it may begin
	news              chan struct{} // it waits for others than before
	waitsFor          string
	paused            bool
	after             []string // the only pipelines that it waits for, and they wait for it
}

func newTurnKeeper() *turnKeeper {
	return &turnKeeper{working: map[string]*turn{}, calls: map[string][]string{}}
}

func newTurn(p *preparedRun) *turn {
	return &turn{
		runID: p.run.ID, pipelineID: p.pipe.ID, title: p.run.Title(),
		about: shortValues(p.values), runs: domain.ReadPipelineFields(p.pipe).Runs, asks: whatIsAsked(p.taskID, p.values),
		begin: make(chan struct{}), news: make(chan struct{}, 1),
		after: domain.Strings(p.run.Props["after"]),
	}
}

func whatIsAsked(taskID string, values map[string]any) string {
	raw, _ := json.Marshal([]any{taskID, values}) // the names come in order
	return string(raw)
}

func (t *turn) run() string { return t.runID }

func (t *turn) pipeline() string { return t.pipelineID }

func (t *turn) of(pipelineID string) bool { return t.pipelineID == pipelineID }

// oneWaits reports whether only one run of its pipeline waits at a time.
func (t *turn) oneWaits() bool { return t.runs != domain.RunsAny }

func (t *turn) wants(asks string) bool { return t.asks == asks }

func (t *turn) name() string { return fmt.Sprintf("%q", t.title) }

// longName tells it from others of the same name.
func (t *turn) longName() string {
	if t.about == "" {
		return t.name()
	}
	return t.name() + " (" + t.about + ")"
}

func (t *turn) alone() bool { return t.runs == domain.RunsAlone }

// staysOut is a paused run that would hold up others if it took its turn: all of them, or those of the
// pipelines that it comes after.
func (t *turn) staysOut() bool { return t.paused && (t.alone() || len(t.after) > 0) }

func (t *turn) pause(on bool) { t.paused = on }

// goesWith reports whether both runs can be at work at the same time.
func (t *turn) goesWith(other *turn) bool {
	if other.alone() || slices.Contains(other.after, t.pipelineID) || t.oneWaits() && other.pipelineID == t.pipelineID {
		return false
	}
	if len(t.after) > 0 {
		return !slices.Contains(t.after, other.pipelineID)
	}
	return !t.alone()
}

func (t *turn) comes() { close(t.begin) }

// waits notes for whom the run waits.
func (t *turn) waits(why string) {
	if why != t.waitsFor {
		t.waitsFor = why
		t.isNews()
	}
}

func (t *turn) reason() string { return t.waitsFor }

// next is true when the turn has come, and false when the run waits for others than before.
func (t *turn) next(ctx context.Context) (came bool, err error) {
	select {
	case <-t.begin: // also when the run was cancelled just now
		return true, context.Cause(ctx)
	default:
	}
	select {
	case <-t.begin:
		return true, context.Cause(ctx)
	case <-t.news:
		return false, nil
	case <-ctx.Done():
		return false, context.Cause(ctx)
	}
}

// enter lets a run begin or puts it at the end of those that wait. Of a pipeline that does not run
// any number at a time only one waits: older is the one that it takes the place of.
func (k *turnKeeper) enter(t *turn) (older string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if i := k.waitingLike(t); t.oneWaits() && i >= 0 {
		older = k.waiting[i].run()
		k.waiting[i] = t // else one that is started often would never have its turn
	} else {
		k.waiting = append(k.waiting, t)
	}
	k.grant()
	return older
}

// sameWaits is the run of a pipeline that waits and would do the same.
func (k *turnKeeper) sameWaits(pipelineID, runs, asks string) (runID string, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := k.waitingOf(pipelineID)
	if runs == domain.RunsAny || i < 0 || !k.waiting[i].wants(asks) {
		return "", false
	}
	return k.waiting[i].run(), true
}

func (k *turnKeeper) waitingOf(pipelineID string) int {
	return slices.IndexFunc(k.waiting, func(t *turn) bool { return t.of(pipelineID) && t.oneWaits() })
}

func (k *turnKeeper) waitingLike(t *turn) int { return k.waitingOf(t.pipeline()) }

// leave ends the turn of a run.
func (k *turnKeeper) leave(runID string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.working, runID)
	k.waiting = slices.DeleteFunc(k.waiting, func(t *turn) bool { return t.run() == runID })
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
		if t.run() == runID {
			t.isNews()
		}
	}
}

// pause notes that a run that waits was paused, or goes on.
func (k *turnKeeper) pause(runID string, on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, t := range k.waiting {
		if t.run() == runID {
			t.pause(on)
		}
	}
	k.grant()
}

func (k *turnKeeper) reasonOf(t *turn) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return t.reason()
}

// grant lets all begin that may.
func (k *turnKeeper) grant() {
	for i := k.mayBegin(); i >= 0; i = k.mayBegin() { // each one changes who is in the way of the others
		t := k.waiting[i]
		k.waiting = slices.Delete(k.waiting, i, i+1)
		k.working[t.run()] = t
		t.comes()
	}
	for _, t := range k.waiting {
		if others := k.inTheWay(t); len(others) > 0 {
			t.waits("Waits until " + strings.Join(namesOf(others), " and ") + " is done")
		}
	}
}

// mayBegin is the next one that begins, or -1.
func (k *turnKeeper) mayBegin() int {
	free := func(t *turn) bool { return !t.staysOut() && len(k.inTheWay(t)) == 0 }
	if i := slices.IndexFunc(k.waiting, func(t *turn) bool { return t.alone() && free(t) }); i >= 0 {
		return i
	}
	return slices.IndexFunc(k.waiting, free)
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

func (t tookItsPlace) newer() string { return t.runID }

// waitForTurn returns when the run may begin, or with why it never will.
func (e *Engine) waitForTurn(ctx context.Context, p *preparedRun) error {
	say := func(props map[string]any) {
		if !e.IsPaused(p.run.ID) { // then it says that
			_, _ = e.store.Patch(store.Automatic(context.WithoutCancel(ctx)), p.run.Ref(), props)
		}
	}
	for waited := p.run.StringProp("status") == "queued"; ; waited = true {
		came, err := p.turn.next(p.runContext)
		if came && waited {
			say(map[string]any{"status": "running", "summary": "Running deterministic & AI steps..."})
		}
		if came || err != nil {
			return err
		}
		say(map[string]any{"status": "queued", "summary": e.turns.reasonOf(p.turn)})
	}
}

// neverBegan ends a run whose turn did not come. A stop of Mabuchii leaves it.
func (e *Engine) neverBegan(ctx context.Context, p *preparedRun, why error) (domain.Record, error) {
	if left(p.runContext) {
		return p.run, ErrStopped
	}
	end := runEnd{Status: "cancelled", Summary: "Cancelled before it began"}
	if newer, ok := why.(tookItsPlace); ok {
		end.Summary, end.Newer = newer.Error(), newer.newer()
	}
	ctx = store.Automatic(context.WithoutCancel(ctx))
	if pipe, err := e.store.Get(ctx, p.pipe.Ref()); err == nil && pipe.StringProp("lastRunId") == p.run.ID {
		_, _ = e.store.Patch(ctx, pipe.Ref(), map[string]any{"status": "cancelled"})
	}
	return e.saveEnd(ctx, p.run.Ref(), end)
}
