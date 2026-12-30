package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

// How the writer works. Each has a setting, and counts while that is not there.
const (
	WriteBatchSetting     = "store.write_batch_ms"
	CheckpointIdleSetting = "store.checkpoint_idle_ms"
	DrainSetting          = "store.drain_ms"

	defaultWriteBatch     = 0 // each write by itself
	defaultCheckpointIdle = 2000
	defaultDrain          = 5000
)

// writer saves, in the background, what the window shows already. It has one goroutine, which
// saves one order after the other, as the owner gave them. It belongs to the Store: whoever wants
// something saved calls Store.Write.
type writer struct {
	store *Store
	ctx   context.Context // ends when Close can wait no longer
	stop  context.CancelFunc
	wake  chan struct{} // holds one: more would mean the same
	ended chan struct{}

	mu      sync.Mutex // guards what follows
	started bool
	over    bool // no new orders
	hurry   bool // somebody waits: do not wait for more orders to save together
	waiting []order
	doing   []order
	failed  map[optimistic.OpID]order // they can be tried again
	lost    []order                   // failed after nobody could be told any more
	idle    chan struct{}             // closed when nothing waits; nil while nobody asks
}

// order is one open write with the way to save it.
type order struct {
	want  optimistic.Request
	title string // of the record, for a message
	ctx   context.Context
	save  func(context.Context) error // nil: just the properties
	told  func(optimistic.Receipt)
}

func (o order) request() optimistic.Request { return o.want }
func (o order) id() optimistic.OpID         { return o.want.ID() }
func (o order) on() domain.Ref              { return o.want.Ref() }
func (o order) plain() bool                 { return o.save == nil }
func (o order) about() string               { return o.title }
func (o order) again(want optimistic.Request) order {
	return order{want: want, title: o.title, ctx: o.ctx, save: o.save, told: o.told}
}

func (o order) tell(r optimistic.Receipt) {
	if o.told != nil {
		o.told(r)
	}
}

// within is the ctx of the order, which also ends with stop. A change made with it is checked
// against what the owner saw.
func (o order) within(stop context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(o.ctx)
	unhook := context.AfterFunc(stop, cancel)
	return withAsked(ctx, o.want), func() { unhook(); cancel() }
}

// saveIn does the whole way of saving it.
func (o order) saveIn(ctx context.Context, s *Store) error {
	if o.save != nil {
		return o.save(ctx)
	}
	_, err := s.Patch(ctx, o.on(), o.want.Patch())
	return err
}

// UnsavedError names what was shown as done and is not saved, because the Store had to close.
type UnsavedError struct{ titles []string }

func (e *UnsavedError) Error() string {
	return "Not saved before closing: " + strings.Join(e.titles, ", ")
}

func newWriter(s *Store) *writer {
	ctx, cancel := context.WithCancel(context.Background())
	return &writer{store: s, ctx: ctx, stop: cancel, wake: make(chan struct{}, 1), ended: make(chan struct{})}
}

// put takes an order. make gives it while nobody else can put one, so that the orders wait in the
// same order in which they are shown. The goroutine begins with the first one.
func (w *writer) put(make func() (order, bool)) (optimistic.OpID, error) {
	if w == nil {
		return 0, errors.New("these data are open to read only")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.over {
		return 0, ErrClosed
	}
	o, ok := make()
	if !ok {
		return 0, ErrNotFound
	}
	w.waiting = append(w.waiting, o)
	if !w.started {
		w.started = true
		go w.run()
	}
	w.nudge()
	return o.id(), nil
}

func (w *writer) nudge() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *writer) run() {
	defer close(w.ended)
	quiet := time.NewTimer(time.Hour)
	quiet.Stop()
	for {
		select {
		case <-w.wake:
			for group := w.next(); len(group) > 0; group = w.next() {
				w.settle(group, w.saveGroup(group))
			}
			if w.closing() {
				return
			}
			quiet.Reset(w.store.millis(w.ctx, CheckpointIdleSetting, defaultCheckpointIdle))
		case <-quiet.C:
			w.store.checkpoint(w.ctx)
		}
	}
}

// next takes the orders to save now: one, or with a time to wait for more, all plain changes in a
// row that are of different records.
func (w *writer) next() []order {
	if first, ok := w.peek(); ok && first.plain() {
		if wait := w.store.millis(w.ctx, WriteBatchSetting, defaultWriteBatch); wait > 0 {
			w.gather(wait)
			return w.takeRow()
		}
	}
	return w.takeOne()
}

func (w *writer) peek() (order, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.waiting) == 0 {
		return order{}, false
	}
	return w.waiting[0], true
}

// gather waits for more orders, but not when somebody waits for these.
func (w *writer) gather(wait time.Duration) {
	enough := time.NewTimer(wait)
	defer enough.Stop()
	for !w.hurried() {
		select {
		case <-enough.C:
			return
		case <-w.wake:
		}
	}
}

func (w *writer) hurried() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hurry || w.over
}

func (w *writer) takeOne() []order {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.takeLocked(min(1, len(w.waiting)))
}

func (w *writer) takeRow() []order {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, seen := 0, map[domain.Ref]bool{}
	for n < len(w.waiting) && w.waiting[n].plain() && !seen[w.waiting[n].on()] {
		seen[w.waiting[n].on()] = true
		n++
	}
	return w.takeLocked(n)
}

func (w *writer) takeLocked(n int) []order {
	w.doing, w.waiting = w.waiting[:n:n], slices.Clone(w.waiting[n:])
	if n == 0 {
		w.hurry = false
		if w.idle != nil {
			close(w.idle)
			w.idle = nil
		}
	}
	return w.doing
}

// saveGroup saves the orders. The answers are in the same order.
func (w *writer) saveGroup(group []order) []error {
	if len(group) == 1 {
		ctx, done := group[0].within(w.ctx)
		defer done()
		return []error{group[0].saveIn(ctx, w.store)}
	}
	errs, changes, at := make([]error, len(group)), []plainChange(nil), []int(nil)
	for i, o := range group {
		ctx, done := o.within(w.ctx)
		defer done()
		change, err := w.store.preparePatch(ctx, o.on(), o.request().Patch())
		if errs[i] = err; err == nil {
			changes, at = append(changes, change), append(at, i)
		}
	}
	for i, err := range w.store.patchTogether(w.ctx, changes) {
		errs[at[i]] = err
	}
	return errs
}

// settle gives the answers: first to what is shown, then to who asked.
func (w *writer) settle(group []order, errs []error) {
	epoch := w.store.Epoch()
	for i, o := range group {
		r := optimistic.Committed(o.id(), epoch)
		if errs[i] != nil {
			r = optimistic.Refused(o.id(), errs[i])
		}
		w.keepFailed(o, r)
		w.store.settled(r)
		o.tell(r)
	}
}

func (w *writer) keepFailed(o order, r optimistic.Receipt) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case r.Err() == nil:
	case w.over:
		w.lost = append(w.lost, o)
	default:
		if w.failed == nil {
			w.failed = map[optimistic.OpID]order{}
		}
		w.failed[o.id()] = o
	}
}

// takeFailed gives a failed order back, once.
func (w *writer) takeFailed(id optimistic.OpID) (order, bool) {
	if w == nil {
		return order{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	o, ok := w.failed[id]
	delete(w.failed, id)
	return o, ok
}

func (w *writer) closing() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.over && len(w.waiting) == 0
}

// flush waits until everything that was ordered so far is saved or refused.
func (w *writer) flush(ctx context.Context) error {
	idle := w.whenIdle()
	if idle == nil {
		return nil
	}
	w.nudge()
	select {
	case <-idle:
		return nil
	case <-w.ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *writer) whenIdle() <-chan struct{} {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.waiting)+len(w.doing) == 0 {
		return nil
	}
	if w.hurry = true; w.idle == nil {
		w.idle = make(chan struct{})
	}
	return w.idle
}

// close takes no new orders, and waits until the others are saved. When that takes too long, it
// gives up the rest and says which they are. Nobody may hold the lock of the Store.
func (w *writer) close() error {
	if w == nil || !w.shut() {
		return nil
	}
	limit := w.store.millis(w.ctx, DrainSetting, defaultDrain)
	if !w.endsIn(limit) {
		w.giveUp()
		w.stop()
		w.endsIn(limit) // the one that it was at ends now, saved or not
	}
	w.stop()
	return w.unsaved()
}

// shut is false when there is nothing to wait for.
func (w *writer) shut() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	first := !w.over
	w.over = true
	w.nudge()
	return first && w.started
}

func (w *writer) endsIn(limit time.Duration) bool {
	late := time.NewTimer(limit)
	defer late.Stop()
	select {
	case <-w.ended:
		return true
	case <-late.C:
		return false
	}
}

func (w *writer) giveUp() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lost, w.waiting = append(w.lost, w.waiting...), nil
}

func (w *writer) unsaved() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	lost := slices.Concat(w.doing, w.lost)
	if len(lost) == 0 {
		return nil
	}
	titles := make([]string, len(lost))
	for i, o := range lost {
		titles[i] = o.about()
	}
	return &UnsavedError{titles: titles}
}

// Write saves other values of some properties in the background. Every Window shows them from now
// on, and shows them no more when they can not be saved. The values are absolute: set says what a
// property is to be, never "the other one".
//
// save is the action that writes them, for a change that rules and others hear of; without one,
// the properties are written and nothing else. It gets the ctx to write with: with that, the
// change is refused with a *ConflictError when somebody else changed the same properties since.
//
// told gets the answer, in the goroutine that writes. It must not wait for another write.
func (s *Store) Write(ctx context.Context, ref domain.Ref, set map[string]any, save func(context.Context) error, told func(optimistic.Receipt)) (optimistic.OpID, error) {
	return s.writer.put(func() (order, bool) {
		rec, ok := s.Latest().Record(ref)
		if !ok {
			var err error
			if rec, err = s.Get(ctx, ref); err != nil {
				return order{}, false
			}
		}
		want := s.memory.begin(rec, set, time.Now())
		return order{want: want, title: rec.Title(), ctx: ctx, save: save, told: told}, true
	})
}

// RetryWrite tries a write that failed again, against the record as it is saved now.
func (s *Store) RetryWrite(ctx context.Context, id optimistic.OpID) (optimistic.OpID, error) {
	failed, ok := s.writer.takeFailed(id)
	if !ok {
		return 0, fmt.Errorf("write %d: %w", id, ErrNotFound)
	}
	rec, err := s.Get(ctx, failed.on())
	if err != nil {
		return 0, err
	}
	return s.writer.put(func() (order, bool) {
		want, ok := s.memory.retry(id, rec, time.Now())
		return failed.again(want), ok
	})
}

// DismissWrite forgets a write that failed.
func (s *Store) DismissWrite(id optimistic.OpID) {
	s.writer.takeFailed(id)
	s.memory.dismiss(id)
}

// Writes are the writes that are not saved yet, and those that failed, the oldest first.
func (s *Store) Writes() []optimistic.PendingOp { return s.memory.writes() }

// Drawn is for the window, after each frame: the owner has seen the open writes.
func (s *Store) Drawn() { s.memory.drawn() }

// settled has the windows show what came of a write.
func (s *Store) settled(r optimistic.Receipt) { s.memory.settle(r) }

// Flush waits until all that was given to Write so far is saved or refused. Whoever writes at once
// or undoes calls it first, so that everything happens as the owner did it.
func (s *Store) Flush(ctx context.Context) error { return s.writer.flush(ctx) }

// millis is a setting that is a time. What is wrong with it counts as not there.
func (s *Store) millis(ctx context.Context, setting string, otherwise int) time.Duration {
	ms := otherwise
	if rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: setting}); err == nil && rec.Props["value"] != nil {
		ms = max(rec.IntProp("value"), 0)
	}
	return time.Duration(ms) * time.Millisecond
}

// checkpoint moves what is in the write-ahead file into the database while nobody waits, so that
// no write has to do it. PASSIVE never waits for a reading. Nobody misses it when it fails.
func (s *Store) checkpoint(ctx context.Context) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if db, err := s.openDBLocked(); err == nil {
		_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE);`)
	}
}
