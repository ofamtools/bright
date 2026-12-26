package mux

import (
	"sync/atomic"
	"time"
)

const (
	// quietAfterExit is how long nothing more has to come after the end of a program whose
	// child still holds the terminal open.
	quietAfterExit = 250 * time.Millisecond
	// longestDrain ends the reading also if such a child never stops writing.
	longestDrain = 3 * time.Second
)

// reading follows the read loop of a terminal, so that the terminal is closed only after the
// last output of its program was read.
type reading struct {
	since atomic.Int64 // when the loop began to wait for output; 0 while it does not wait
	ended chan struct{}
}

func newReading() *reading { return &reading{ended: make(chan struct{})} }

func (r *reading) wait() { r.since.Store(time.Now().UnixNano()) }
func (r *reading) got()  { r.since.Store(0) }
func (r *reading) end()  { close(r.ended) }

func (r *reading) done() <-chan struct{} { return r.ended }

// drain returns when everything that an ended program wrote was read. The terminal then
// reports its end, unless a child still has it open. A loop that is busy, or that did not get
// to run yet, is not quiet.
func (r *reading) drain() {
	tick := time.NewTicker(quietAfterExit / 10)
	defer tick.Stop()
	exit := time.Now()
	for time.Since(exit) < longestDrain {
		select {
		case <-r.ended:
			return
		case <-tick.C:
			from := time.Unix(0, r.since.Load())
			if from.Before(exit) {
				from = exit
			}
			if r.since.Load() != 0 && time.Since(from) >= quietAfterExit {
				return
			}
		}
	}
}
