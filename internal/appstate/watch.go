package appstate

import (
	"context"
	"slices"

	"bright/internal/tui/value"
)

// watcher has room for one change. What happens before that is received is added to it, so nobody waits for
// a slow reader and a reader misses nothing. All of it happens under the lock of the State.
type watcher struct {
	sel Selector
	out chan StateChange
}

// Watch ends, and closes the channel, with ctx.
func (s *State) Watch(ctx context.Context, sel Selector) <-chan StateChange {
	w := newWatcher(sel)
	s.mu.Lock()
	s.watchers[w] = struct{}{}
	s.mu.Unlock()
	context.AfterFunc(ctx, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, w)
		w.stop()
	})
	return w.changes()
}

func (s *State) regionChanged(id value.RegionID) {
	for w := range s.watchers {
		w.region(id)
	}
}

func (s *State) recordChanged(ref value.Ref, number int64) {
	noun := Scope(ref.Kind)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.versions[noun] = max(s.versions[noun], number)
	for w := range s.watchers {
		w.record(noun, Scope(ref.Kind+":"+ref.ID), number)
	}
}

func newWatcher(sel Selector) *watcher {
	return &watcher{
		sel: Selector{Regions: slices.Clone(sel.Regions), Scopes: slices.Clone(sel.Scopes)},
		out: make(chan StateChange, 1),
	}
}

func (w *watcher) changes() <-chan StateChange { return w.out }
func (w *watcher) stop()                       { close(w.out) }

func (w *watcher) all() bool { return len(w.sel.Regions) == 0 && len(w.sel.Scopes) == 0 }

func (w *watcher) region(id value.RegionID) {
	if w.all() || slices.Contains(w.sel.Regions, id) {
		w.add(func(c *StateChange) {
			if !slices.Contains(c.Regions, id) {
				c.Regions = append(c.Regions, id)
			}
		})
	}
}

func (w *watcher) record(noun, record Scope, number int64) {
	if w.all() || slices.Contains(w.sel.Scopes, noun) {
		w.epoch(Epoch{noun, number})
	}
	if slices.Contains(w.sel.Scopes, record) {
		w.epoch(Epoch{record, number})
	}
}

func (w *watcher) epoch(e Epoch) {
	w.add(func(c *StateChange) {
		if i := slices.IndexFunc(c.Epochs, func(old Epoch) bool { return old.Scope == e.Scope }); i >= 0 {
			c.Epochs[i].Number = max(c.Epochs[i].Number, e.Number)
			return
		}
		c.Epochs = append(c.Epochs, e)
	})
}

// add puts one more thing into the change that waits.
func (w *watcher) add(more func(*StateChange)) {
	var c StateChange
	select {
	case c = <-w.out:
	default:
	}
	more(&c)
	w.out <- c // there is room: only add sends, and it has just taken what was there
}
