package store

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Refresher keeps the memory of a Store true. It has one goroutine, which is the only one that
// reads for the memory: it takes in what was written and publishes the next Snapshot. What is
// written while it reads goes into the snapshot after that, however many writes it is.
//
// Nobody tells it what is out of date. The Store wakes it whenever the epoch moves, and who needs
// a snapshot with all writes so far asks for it and waits.
type Refresher struct {
	store   *Store
	data    *mirror // for the goroutine only
	publish func(*Snapshot)
	wake    chan struct{} // holds one: more would mean the same
	cancel  context.CancelFunc
	ended   chan struct{}

	mu      sync.Mutex // guards what follows
	waiting []waiter
	busy    bool // everything is being read
	over    bool
}

// waiter wants a snapshot with everything that was written before it asked.
type waiter struct {
	patient bool // also when everything has to be read for it
	told    chan error
}

func (w waiter) waits() bool    { return w.patient }
func (w waiter) tell(err error) { w.told <- err }

// hears waits for the answer.
func (w waiter) hears(ctx context.Context) error {
	select {
	case err := <-w.told:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// errNotQuick is for who does not want to wait until everything is read. The tables are quicker.
var errNotQuick = errors.New("everything has to be read again")

// readAgainAfter is how long it waits when the database could not be asked at all.
const readAgainAfter = time.Second

func startRefresher(s *Store, publish func(*Snapshot)) *Refresher {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Refresher{store: s, data: newMirror(s), publish: publish, wake: make(chan struct{}, 1), cancel: cancel, ended: make(chan struct{})}
	go r.run(ctx)
	return r
}

// nudge says that something was written. It never waits, so the writer can hold its lock.
func (r *Refresher) nudge() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// ask waits until everything that was written so far is published.
func (r *Refresher) ask(ctx context.Context, patient bool) error {
	w := waiter{patient: patient, told: make(chan error, 1)}
	if err := r.join(w); err != nil {
		return err
	}
	r.nudge()
	return w.hears(ctx)
}

func (r *Refresher) join(w waiter) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.over:
		return ErrClosed
	case r.busy && !w.waits():
		return errNotQuick
	}
	r.waiting = append(r.waiting, w)
	return nil
}

func (r *Refresher) run(ctx context.Context) {
	defer close(r.ended)
	for {
		select {
		case <-ctx.Done():
			tell(r.end(), ErrClosed)
			return
		case <-r.wake:
			r.pass(ctx)
		}
	}
}

// pass takes in all that was written until now, and answers those who asked before it began.
func (r *Refresher) pass(ctx context.Context) {
	asked := r.asked()
	if r.data.current() {
		tell(asked, nil)
		return
	}
	if r.data.catchUp(ctx) {
		r.hand(ctx)
		tell(asked, nil)
		if len(r.wake) == 0 {
			r.data.shown().Relations() // so that no frame has to make the list
		}
		return
	}
	patient, others := r.begin(asked)
	tell(others, errNotQuick)
	if len(patient) > 0 || r.data.shown().Epoch() != r.store.Epoch() {
		_, err := r.data.Refresh(ctx)
		if ctx.Err() == nil {
			r.hand(ctx)
		}
		tell(patient, err)
		if err != nil && r.data.shown().Epoch() != r.store.Epoch() {
			time.AfterFunc(readAgainAfter, r.nudge)
		}
	}
	r.rest()
}

// hand publishes what was read, after the rows that go with it.
func (r *Refresher) hand(ctx context.Context) {
	next := r.data.shown()
	r.store.renewSide(ctx, next)
	r.publish(next)
}

func (r *Refresher) asked() []waiter {
	r.mu.Lock()
	defer r.mu.Unlock()
	asked := r.waiting
	r.waiting = nil
	return asked
}

// begin parts those who wait while everything is read from those who do not.
func (r *Refresher) begin(asked []waiter) (patient, others []waiter) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy = true
	for _, w := range append(asked, r.waiting...) {
		if w.waits() {
			patient = append(patient, w)
		} else {
			others = append(others, w)
		}
	}
	r.waiting = nil
	return patient, others
}

func (r *Refresher) rest() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.busy = false
}

func (r *Refresher) end() []waiter {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.over = true
	asked := r.waiting
	r.waiting = nil
	return asked
}

// stop ends the goroutine and waits for it. Nobody may hold the lock of the Store.
func (r *Refresher) stop() {
	r.cancel()
	<-r.ended
}

func tell(waiting []waiter, err error) {
	for _, w := range waiting {
		w.tell(err)
	}
}
