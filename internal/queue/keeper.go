package queue

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

const (
	lookAtLeast = 30 * time.Second       // also when nothing was heard
	gather      = 200 * time.Millisecond // changes that come close together count as one
)

// Tell gives a text to the one in a pane and says what became of it.
type Tell func(ctx context.Context, paneID, text string) (string, error)

// Keeper looks after the queues: it has entries made ready, starts what is due, and writes down
// how runs ended. It remembers nothing that matters. After a restart it finds all of it in the
// entries and the runs.
type Keeper struct {
	store *store.Store
	start pipeline.Starter
	runs  *store.Kept
	pipes *store.Kept

	mu       sync.Mutex
	tell     Tell
	head     Head
	stands   Stands
	starting map[string]string // the pipelines of runs that have not come back, by entry or queue
	left     map[string]bool   // runs that a restart cut off, and nothing goes on with them
	stopping bool
	quit     context.CancelFunc
	ended    chan struct{}

	wake chan struct{}
}

// NewKeeper makes one that does nothing before Start.
func NewKeeper(st *store.Store, start pipeline.Starter) *Keeper {
	return &Keeper{store: st, start: start, runs: st.Keep("run"), pipes: st.Keep("pipeline"), starting: map[string]string{}, left: map[string]bool{}, wake: make(chan struct{}, 1)}
}

// Use says how an agent hears that its entry came back, and how the commit of a branch is read.
// Without them nobody is told, and an entry stands for the commit it was handed in with. The
// branch of an entry is read when it has been made ready and right before a queue starts with it, and
// not in between. stands is asked at each look, but only for entries that wait for another commit there.
func (k *Keeper) Use(tell Tell, head Head, stands Stands) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tell, k.head, k.stands = tell, head, stands
}

func (k *Keeper) standing() Stands {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stands
}

func (k *Keeper) uses() (Tell, Head) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.tell, k.head
}

// Start looks at the queues now, after each change, and when one is due.
func (k *Keeper) Start() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ended != nil || k.stopping {
		return
	}
	ctx, quit := context.WithCancel(context.Background())
	k.quit, k.ended = quit, make(chan struct{})
	go k.watch(ctx, k.ended)
}

// Stop ends it and is false when that takes longer. Runs that it started go on.
func (k *Keeper) Stop(limit time.Duration) bool {
	k.mu.Lock()
	k.stopping = true
	quit, ended := k.quit, k.ended
	k.mu.Unlock()
	if ended == nil {
		return true
	}
	quit()
	select {
	case <-ended:
		return true
	case <-time.After(limit):
		return false
	}
}

func (k *Keeper) watch(ctx context.Context, ended chan struct{}) {
	defer close(ended)
	defer k.store.Subscribe(func(ev domain.Event) {
		if slices.Contains([]string{"queue", kind, "run"}, ev.Ref.Kind) {
			k.lookSoon()
		}
	})()
	said := ""
	for {
		next, err := k.look(ctx, time.Now())
		if ctx.Err() != nil {
			return
		}
		if err != nil && err.Error() != said {
			said = err.Error()
			fmt.Fprintf(os.Stderr, "mabuchii daemon: queues: %v\n", err)
		}
		wait := lookAtLeast
		if !next.IsZero() {
			wait = min(wait, max(gather, time.Until(next)))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			continue
		case <-k.wake:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(gather):
		}
	}
}

func (k *Keeper) lookSoon() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// look does all that has to be done at a moment, and says when a queue is due next. What was
// started and what the engine is busy with is asked before the store: a run that ends in between
// is then seen as ended, and never as missing.
func (k *Keeper) look(ctx context.Context, now time.Time) (next time.Time, err error) {
	ctx = store.Automatic(ctx)
	k.mu.Lock()
	starting, left := maps.Clone(k.starting), maps.Clone(k.left)
	k.mu.Unlock()
	queues, err := k.store.List(ctx, domain.Query{Kind: "queue"})
	if err != nil || len(queues) == 0 {
		return next, err
	}
	var followed []string
	follower, knows := k.start.(pipeline.Follower)
	if knows {
		followed, err = follower.Active()
		knows = err == nil
	}
	runs, err := readRuns(ctx, k.runs, k.pipes, followed, knows, left, now)
	if err != nil {
		return next, err
	}
	var all error
	for _, q := range queues {
		if q.StringProp("queueKind") == "tag_work" {
			continue
		}
		at, err := k.lookAt(ctx, q, runs, starting, now)
		if err != nil {
			all = errors.Join(all, fmt.Errorf("%s: %w", q.Title(), err))
		}
		if !at.IsZero() && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next, all
}

func (k *Keeper) lookAt(ctx context.Context, q domain.Record, runs *runBook, starting map[string]string, now time.Time) (time.Time, error) {
	entries, err := entriesOf(ctx, k.store, q.ID, false)
	if err != nil {
		return time.Time{}, err
	}
	run, begin, started := runs.started(q.ID)
	busy := starting[q.ID] != "" || started && runs.live(run)
	if started && starting[q.ID] == "" && runs.unsure(run) {
		k.askFor(run)
	}
	for i := range entries {
		if run, ok := runs.makes(entries[i]); ok && domain.EntryWaits(entries[i].StringProp("state")) && starting[entries[i].ID] == "" && runs.unsure(run) {
			k.askFor(run)
		}
		if entries[i], err = k.settle(ctx, q, entries[i], runs, now); err != nil {
			return time.Time{}, err
		}
		if entries[i], err = k.notFromTomorrow(ctx, entries[i], now); err != nil {
			return time.Time{}, err
		}
		if started && !busy {
			if entries[i], err = k.passedOver(ctx, entries[i], runs, run, begin, now); err != nil {
				return time.Time{}, err
			}
		}
		if entries[i], err = k.repairedMeanwhile(ctx, entries[i], now); err != nil {
			return time.Time{}, err
		}
		k.dropRun(entries[i], runs)
		if err := k.tellOf(ctx, entries[i], now); err != nil {
			return time.Time{}, err
		}
	}
	if err := k.hold(ctx, q, entries, runs); err != nil {
		return time.Time{}, err
	}
	if q.BoolProp("held") {
		return time.Time{}, nil
	}
	if err := k.makeReady(ctx, q, entries, runs, starting, now); err != nil {
		return time.Time{}, err
	}
	if q, err = k.asked(ctx, q, entries, started && begin.wasAskedFor(q), now); err != nil {
		return time.Time{}, err
	}
	if busy || slices.ContainsFunc(entries, func(e domain.Record) bool { return e.StringProp("state") == domain.EntryTaken }) {
		return time.Time{}, nil
	}
	at, due := domain.QueueStartsAt(q, entries, runs.goesOnIn(q))
	if !due {
		return time.Time{}, nil
	}
	if at.After(now) && !q.BoolProp("startNow") {
		return at, nil
	}
	if runs.hasNoTurn(q.StringProp("runPipelineId"), starting) {
		return time.Time{}, nil
	}
	return time.Time{}, k.startWith(ctx, q, entries, runs, now)
}

// makeReady starts the pipeline that makes an entry ready, honoring q's maxReady concurrency cap
// (1 = strictly serial, 0 = unlimited). When readyPipelineId is empty, entries become ready at once.
func (k *Keeper) makeReady(ctx context.Context, q domain.Record, entries []domain.Record, runs *runBook, starting map[string]string, now time.Time) (err error) {
	pipe := q.StringProp("readyPipelineId")
	maxReady := q.IntProp("maxReady")
	active := 0
	if pipe != "" && maxReady > 0 {
		for _, e := range entries {
			if _, made := runs.makes(e); made || starting[e.ID] != "" {
				active++
			}
		}
	}
	for i, e := range entries {
		if _, made := runs.makes(e); made || e.StringProp("state") != domain.EntryGettingReady || starting[e.ID] != "" {
			continue
		}
		if pipe == "" { // nothing has to be done for it
			if entries[i], err = k.isReady(ctx, q, e, "", now); err != nil {
				return err
			}
			continue
		}
		if maxReady > 0 && active >= maxReady {
			break
		}
		earlier, err := k.store.Get(ctx, domain.Ref{Kind: kind, ID: e.StringProp("replacesId")})
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		active++
		k.begin(e.ID, pipeline.RunRequest{PipelineID: pipe, Values: valuesOf(e, earlier)}, runs, func(err error) {
			_, _ = k.write(context.Background(), e, to(domain.EntryWaitsForYou, "It could not be started\n"+err.Error(), now))
		})
	}
	return nil
}

// startWith starts the queue with what is ready, after a last look at the branches: what has a
// newer commit is made ready again, and the others wait for it only as they do for any other. What
// nobody can read just now does not hold them up.
func (k *Keeper) startWith(ctx context.Context, q domain.Record, entries []domain.Record, runs *runBook, now time.Time) error {
	_, head := k.uses()
	maxRetries, maxBatch := q.IntProp("maxRetries"), q.IntProp("maxBatch")
	var with []domain.Record
	for _, e := range entries {
		if e.StringProp("state") == domain.EntryReady {
			props, unsure, err := newerWith(ctx, e, head, now, maxRetries)
			if err != nil {
				return err
			}
			if unsure {
				if _, err = k.say(ctx, e, props); err != nil {
					return err
				}
				continue
			}
			if props != nil {
				if e, err = k.write(ctx, e, props); err != nil {
					return err
				}
				k.lookSoon()
			}
		}
		with = append(with, e)
	}
	if at, due := domain.QueueStartsAt(q, with, runs.goesOnIn(q)); !due || at.After(now) && !q.BoolProp("startNow") {
		return nil
	}
	offered, offeredCount := stamp(now), 0
	for i, e := range with {
		if e.StringProp("state") == domain.EntryReady {
			if maxBatch > 0 && offeredCount >= maxBatch {
				break
			}
			props := map[string]any{offerValue: offered}
			if !e.BoolProp("goesAlong") {
				props["reason"] = nil // git could be asked again
			}
			rec, err := k.write(ctx, e, props)
			if err != nil {
				return err
			}
			with[i] = rec
			offeredCount++
		}
	}
	values := map[string]any{"queueId": q.ID, offerValue: offered, startValue: q.StringProp(startValue)}
	k.begin(q.ID, pipeline.RunRequest{PipelineID: q.StringProp("runPipelineId"), Values: values}, runs, func(err error) {
		for _, e := range with {
			if e.StringProp("state") == domain.EntryReady {
				_, _ = k.write(context.Background(), e, to(domain.EntryWaitsForYou, "The queue could not start\n"+err.Error(), now))
			}
		}
	})
	return nil
}

// asked takes the wish for a start at once off, when it has started or nothing is left for it.
func (k *Keeper) asked(ctx context.Context, q domain.Record, entries []domain.Record, started bool, now time.Time) (domain.Record, error) {
	if !q.BoolProp("startNow") {
		return q, nil
	}
	if q.StringProp("startNowAt") == "" { // somebody only set the field
		return k.store.Patch(ctx, q.Ref(), map[string]any{"startNowAt": stamp(now)})
	}
	some := slices.ContainsFunc(entries, func(e domain.Record) bool {
		state := e.StringProp("state")
		return state == domain.EntryReady || state == domain.EntryGettingReady
	})
	if some && !started {
		return q, nil
	}
	return k.store.Patch(ctx, q.Ref(), map[string]any{"startNow": nil, "startNowAt": nil})
}

// askFor asks the engine what became of a run that it is not busy with, as after a restart. It
// starts nothing: the run is there. What the answer changes is seen at the next look.
func (k *Keeper) askFor(run domain.Record) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stopping || k.starting[run.ID] != "" {
		return
	}
	k.starting[run.ID] = run.StringProp("pipelineId")
	go func() {
		now, err := k.start.Start(context.Background(), pipeline.RunRequest{PipelineID: run.StringProp("pipelineId"), RunID: run.ID})
		k.mu.Lock()
		delete(k.starting, run.ID)
		if errors.Is(err, pipeline.ErrLeftBehind) {
			k.left[now.ID] = true
		}
		k.mu.Unlock()
		if err == nil || errors.Is(err, pipeline.ErrLeftBehind) {
			k.lookSoon()
		}
	}()
}

// begin starts a pipeline and does not wait for it. failed is called when there is no run. A
// pipeline that is at work and runs one at a time is left for a later look.
func (k *Keeper) begin(key string, req pipeline.RunRequest, runs *runBook, failed func(error)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stopping || k.starting[key] != "" || runs.hasNoTurn(req.PipelineID, k.starting) {
		return
	}
	k.starting[key] = req.PipelineID
	go func() {
		run, err := k.start.Start(context.Background(), req)
		if err != nil && run.ID == "" && !errors.Is(err, pipeline.ErrStopped) {
			failed(err)
		}
		k.mu.Lock()
		delete(k.starting, key)
		k.mu.Unlock()
		k.lookSoon()
	}()
}
