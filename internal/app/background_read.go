package app

import (
	"sync"
	"time"
)

// readPause is the least time between two reads, however fast records change.
const readPause = time.Second

// backgroundRead reads what a page shows in the background, while the page is on the screen.
type backgroundRead[T any] struct {
	mu     sync.Mutex
	busy   bool
	ready  *T
	epoch  int64
	readAt time.Time
}

// begin reports whether a read should start now, and marks it as started.
func (f *backgroundRead[T]) begin(epoch int64, due bool, now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy || !due && (epoch == f.epoch || now.Sub(f.readAt) < readPause) {
		return false
	}
	f.busy, f.epoch, f.readAt = true, epoch, now
	return true
}

func (f *backgroundRead[T]) finish(read T) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.busy, f.ready = false, &read
}

// take returns what was read since the last time.
func (f *backgroundRead[T]) take() (T, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out T
	if f.ready == nil {
		return out, false
	}
	out, f.ready = *f.ready, nil
	return out, true
}
