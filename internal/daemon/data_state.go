package daemon

import (
	"context"
	"fmt"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/store"
)

// Data is how a daemon gets at its saved data.
type Data interface {
	Path() string
	Open(ctx context.Context) (*store.Store, error)
	// MoveOn adds what this version brings. Done twice, it changes nothing the second time.
	MoveOn(ctx context.Context, st *store.Store) error
}

const (
	moveAgainAfter = 5 * time.Second
	moveAgainMax   = time.Minute
)

// dataState is why the data of a daemon that runs are not ready: they are not open yet, or not
// moved on to its version. Empty means that they are ready.
type dataState struct {
	mu   sync.Mutex
	why  string
	move func(ctx context.Context) (why string)
	stop context.CancelFunc
	ctx  context.Context

	trying sync.Mutex // one try at a time
}

func (d *dataState) set(why string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.why = why
}

func (d *dataState) text() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.why
}

// follow keeps why the data are not moved on, and has move try again until it says nothing.
func (d *dataState) follow(why string, move func(context.Context) string, w *work) {
	ctx, stop := context.WithCancel(context.Background())
	d.mu.Lock()
	d.why, d.move, d.ctx, d.stop = why, move, ctx, stop
	d.mu.Unlock()
	go func() {
		for wait := moveAgainAfter; d.text() != ""; wait = min(2*wait, moveAgainMax) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if !w.begin() {
				return
			}
			d.tryNow()
			w.end()
		}
	}()
}

// tryNow moves the data on, unless they are.
func (d *dataState) tryNow() {
	d.trying.Lock()
	defer d.trying.Unlock()
	d.mu.Lock()
	why, move, ctx := d.why, d.move, d.ctx
	d.mu.Unlock()
	if why == "" || move == nil {
		return
	}
	d.set(move(ctx))
}

func (d *dataState) end() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stop != nil {
		d.stop()
	}
}

// moveData moves the data of st on and says why it did not work.
func moveData(ctx context.Context, data Data, st *store.Store) (why string) {
	err := data.MoveOn(ctx, st)
	if err == nil {
		return ""
	}
	of := "an older version"
	if saved, serr := st.SavedBy(ctx); serr == nil && saved != "" {
		of = saved
	}
	return fmt.Sprintf("The saved data are still of %s, not of %s: %v. The daemon tries again by itself; g U tries it now", of, buildinfo.Current().Version, err)
}
