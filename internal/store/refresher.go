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
// What a snapshot left out and somebody asks for is read beside that, by a goroutine for as long as
// it takes, so that no write waits for it. The next snapshot after it has it.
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

	wanted  map[demand]bool // all that the snapshots ever asked for
	todo    []demand        // of that, what nobody began to read
	loading bool            // some of it is being read, or waits in came
	came    *warmed
	loads   sync.WaitGroup // only the goroutine begins one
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
	r := &Refresher{store: s, publish: publish, wake: make(chan struct{}, 1), cancel: cancel, ended: make(chan struct{}), wanted: map[demand]bool{}}
	r.data = newMirror(s).asking(r.want)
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

// want has something read that the snapshots left out. It never waits and reads nothing itself, so a
// frame can call it, and the same thing is read only once.
func (r *Refresher) want(d demand) {
	if r.noteWanted(d) {
		r.nudge()
	}
}

func (r *Refresher) noteWanted(d demand) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.over || r.wanted[d] || d.wholeNoun() && r.wanted[demandKind(d.on().Kind, true)] {
		return false
	}
	r.wanted[d], r.todo = true, append(r.todo, d)
	return true
}

// load begins to read what is wanted, unless that is going on.
func (r *Refresher) load(ctx context.Context) {
	if asked := r.nextLoad(); len(asked) > 0 {
		r.loads.Go(func() {
			got, err := r.store.readDemands(ctx, asked)
			if r.arrived(got); err != nil && ctx.Err() == nil {
				time.AfterFunc(readAgainAfter, func() { r.loadAgain(asked) })
			}
			r.nudge()
		})
	}
}

func (r *Refresher) nextLoad() []demand {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loading || len(r.todo) == 0 {
		return nil
	}
	asked := r.todo
	r.todo, r.loading = nil, true
	return asked
}

// arrived keeps what was read until the goroutine takes it. It is nil after a mistake.
func (r *Refresher) arrived(got *warmed) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.came, r.loading = got, !got.none()
}

func (r *Refresher) takeArrived() *warmed {
	r.mu.Lock()
	defer r.mu.Unlock()
	came := r.came
	if !came.none() {
		r.came, r.loading = nil, false
	}
	return came
}

func (r *Refresher) loadAgain(asked []demand) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.over {
		r.todo = append(r.todo, asked...)
		r.nudge()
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
			r.loads.Wait()
			return
		case <-r.wake:
			r.pass(ctx)
		}
	}
}

// pass takes in all that was written until now, and answers those who asked before it began.
func (r *Refresher) pass(ctx context.Context) {
	asked, came := r.asked(), r.takeArrived()
	r.load(ctx)
	if came.none() && r.data.current() {
		tell(asked, nil)
		return
	}
	if r.data.catchUp(ctx, came) {
		r.hand(ctx)
		tell(asked, nil)
		if len(r.wake) == 0 {
			r.data.shown().Relations() // so that no frame has to make the list
		}
		return
	}
	patient, others := r.begin(asked)
	tell(others, errNotQuick)
	if len(patient) > 0 || !came.none() || r.data.shown().Epoch() != r.store.Epoch() {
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
