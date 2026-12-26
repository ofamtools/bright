package mux

import (
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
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
	take  sync.Mutex // held while output is taken from the terminal and put on the screen
	held  atomic.Bool
}

func newReading() *reading { return &reading{ended: make(chan struct{})} }

func (r *reading) wait() { r.since.Store(time.Now().UnixNano()) }
func (r *reading) got()  { r.since.Store(0) }
func (r *reading) end()  { close(r.ended) }

func (r *reading) done() <-chan struct{} { return r.ended }

// next waits for output and gives it to use. What was taken from the terminal is always used:
// a hold comes before the read, not between the two.
func (r *reading) next(ptmx *os.File, buf []byte, use func([]byte)) (int, error) {
	r.wait()
	awaitOutput(ptmx)
	r.take.Lock()
	defer r.take.Unlock()
	n, err := ptmx.Read(buf)
	r.got()
	if n > 0 {
		use(buf[:n])
	}
	return n, err
}

// awaitOutput returns when a read would not block, and takes nothing.
func awaitOutput(f *os.File) {
	conn, err := f.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Read(func(fd uintptr) bool {
		wait := -1
		if flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0); err == nil && flags&unix.O_NONBLOCK != 0 {
			wait = 0 // Go waits for it
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		for {
			n, err := unix.Poll(fds, wait)
			if err != unix.EINTR {
				return n != 0 || err != nil
			}
		}
	})
}

// hold leaves what comes from now on in the terminal, for the next daemon. It returns false if
// the loop does not get done with what it has taken.
func (r *reading) hold(limit time.Duration) bool {
	held := make(chan struct{})
	go func() {
		r.take.Lock()
		select {
		case held <- struct{}{}:
		case <-time.After(limit):
			r.take.Unlock()
		}
	}()
	select {
	case <-held:
		r.held.Store(true)
		r.got() // a held loop is not quiet, there can be output that it did not take
		return true
	case <-time.After(limit):
		return false
	}
}

// release ends a hold.
func (r *reading) release() {
	if r.held.CompareAndSwap(true, false) {
		r.wait()
		r.take.Unlock()
	}
}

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
