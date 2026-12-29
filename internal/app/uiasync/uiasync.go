package uiasync

import (
	"iter"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
)

const tailRefreshMinGap = 120 * time.Millisecond

type cachedPaneGetter interface {
	CachedGet(paneID string) (mux.PaneInfo, bool)
}

// LivePane resolves paneID without triggering a synchronous daemon RPC on cache misses.
// Remote daemon clients answer from their push-cached pane list; in-process backends read memory.
func LivePane(backend mux.Backend, paneID string) (mux.PaneInfo, bool) {
	if backend == nil || paneID == "" {
		return mux.PaneInfo{}, false
	}
	if cg, ok := backend.(cachedPaneGetter); ok {
		return cg.CachedGet(paneID)
	}
	return backend.Get(paneID)
}

// State holds asynchronous UI-thread offload caches (recent pane lines, exited pane closes,
// and optimistic decision-seen tracking) with zero exported fields.
type State struct {
	tails  tailCache
	closes closeQueue
	seen   seenTracker
}

// New constructs an initialized async helper state for an App.
func New() *State { return &State{} }

// RecentLines returns the last n lines of paneID without blocking the UI thread on remote RPCs.
// Closed/missing panes short-circuit with nil. In-process backends populate synchronously;
// remote daemon backends serve cached lines immediately and refresh in the background.
func (s *State) RecentLines(
	backend mux.Backend,
	paneID string,
	n int,
	clean bool,
	askExtra int,
	cleanFn func([]string, int) []string,
	onReady func(),
) []string {
	if s == nil {
		return nil
	}
	return s.tails.get(backend, paneID, n, clean, askExtra, cleanFn, onReady)
}

// ClosePane closes an exited pane synchronously for in-process backends and in a deduplicated
// background goroutine for remote daemon backends.
func (s *State) ClosePane(backend mux.Backend, paneID string, onDone func()) {
	if s == nil {
		if backend != nil && paneID != "" {
			_ = backend.Close(paneID)
		}
		return
	}
	s.closes.closePane(backend, paneID, onDone)
}

// MarkSeen optimistically records ref as seen at at and persists asynchronously once per ref.
func (s *State) MarkSeen(ref domain.Ref, at time.Time, persist func(domain.Ref, time.Time), onDone func()) bool {
	if s == nil {
		if persist != nil {
			persist(ref, at)
		}
		return true
	}
	return s.seen.mark(ref, at, persist, onDone)
}

// Overlay applies any pending optimistic seenAt timestamp to a decision/question record.
func (s *State) Overlay(rec domain.Record) domain.Record {
	if s == nil {
		return rec
	}
	return s.seen.overlay(rec)
}

// OverlaySeq wraps a record sequence for decision/question kinds when optimistic seen entries exist.
func (s *State) OverlaySeq(kind string, seq iter.Seq[domain.Record]) iter.Seq[domain.Record] {
	if s == nil || (kind != "decision" && kind != "question") || !s.seen.any() {
		return seq
	}
	return func(yield func(domain.Record) bool) {
		for rec := range seq {
			if !yield(s.seen.overlay(rec)) {
				return
			}
		}
	}
}

type tailEntry struct {
	epoch   uint64
	n       int
	clean   bool
	lines   []string
	fetched time.Time
}

func (e tailEntry) matches(epoch uint64, n int, clean bool) bool {
	return e.epoch == epoch && e.n == n && e.clean == clean && !e.fetched.IsZero()
}

func (e tailEntry) value() []string { return e.lines }
func (e tailEntry) recent(now time.Time) bool {
	return !e.fetched.IsZero() && now.Sub(e.fetched) < tailRefreshMinGap
}

type tailCache struct {
	mu       sync.Mutex
	entries  map[string]tailEntry
	inflight map[string]bool
}

func (c *tailCache) get(
	backend mux.Backend,
	paneID string,
	n int,
	clean bool,
	askExtra int,
	cleanFn func([]string, int) []string,
	onReady func(),
) []string {
	if paneID == "" || backend == nil || n <= 0 {
		return nil
	}
	info, ok := LivePane(backend, paneID)
	if !ok {
		c.drop(paneID)
		return nil
	}
	ask := n
	if clean {
		ask += askExtra
	}
	now := time.Now()
	c.mu.Lock()
	entry, has := c.entries[paneID]
	if has && entry.matches(info.Epoch, n, clean) {
		lines := entry.value()
		c.mu.Unlock()
		return lines
	}
	if !backend.IsRemote() {
		c.mu.Unlock()
		lines, err := backend.RecentLines(paneID, ask)
		if err != nil {
			return nil
		}
		if clean && cleanFn != nil {
			lines = cleanFn(lines, n)
		}
		c.store(paneID, tailEntry{epoch: info.Epoch, n: n, clean: clean, lines: lines, fetched: now})
		return lines
	}
	stale := entry.value()
	if c.inflight[paneID] || (has && entry.recent(now)) {
		c.mu.Unlock()
		return stale
	}
	if c.inflight == nil {
		c.inflight = map[string]bool{}
	}
	c.inflight[paneID] = true
	c.mu.Unlock()

	epoch := info.Epoch
	go func() {
		lines, err := backend.RecentLines(paneID, ask)
		if err == nil && clean && cleanFn != nil {
			lines = cleanFn(lines, n)
		}
		changed := false
		c.mu.Lock()
		delete(c.inflight, paneID)
		if err == nil {
			prev := c.entries[paneID]
			changed = !slices.Equal(prev.value(), lines)
			if c.entries == nil {
				c.entries = map[string]tailEntry{}
			}
			c.entries[paneID] = tailEntry{epoch: epoch, n: n, clean: clean, lines: lines, fetched: time.Now()}
		}
		c.mu.Unlock()
		if changed && onReady != nil {
			onReady()
		}
	}()
	return stale
}

func (c *tailCache) store(paneID string, e tailEntry) {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]tailEntry{}
	}
	c.entries[paneID] = e
	c.mu.Unlock()
}

func (c *tailCache) drop(paneID string) {
	c.mu.Lock()
	delete(c.entries, paneID)
	c.mu.Unlock()
}

type closeQueue struct {
	mu      sync.Mutex
	pending map[string]bool
}

func (q *closeQueue) closePane(backend mux.Backend, paneID string, onDone func()) {
	if backend == nil || paneID == "" {
		return
	}
	if !backend.IsRemote() {
		_ = backend.Close(paneID)
		return
	}
	q.mu.Lock()
	if q.pending[paneID] {
		q.mu.Unlock()
		return
	}
	if q.pending == nil {
		q.pending = map[string]bool{}
	}
	q.pending[paneID] = true
	q.mu.Unlock()

	go func() {
		_ = backend.Close(paneID)
		q.mu.Lock()
		delete(q.pending, paneID)
		q.mu.Unlock()
		if onDone != nil {
			onDone()
		}
	}()
}

type seenTracker struct {
	mu      sync.Mutex
	has     atomic.Bool
	entries map[domain.Ref]time.Time
}

func (t *seenTracker) any() bool { return t.has.Load() }

func (t *seenTracker) mark(ref domain.Ref, at time.Time, persist func(domain.Ref, time.Time), onDone func()) bool {
	t.mu.Lock()
	if _, exists := t.entries[ref]; exists {
		t.mu.Unlock()
		return false
	}
	if t.entries == nil {
		t.entries = map[domain.Ref]time.Time{}
	}
	t.entries[ref] = at
	t.has.Store(true)
	t.mu.Unlock()

	go func() {
		if persist != nil {
			persist(ref, at)
		}
		if onDone != nil {
			onDone()
		}
	}()
	return true
}

func (t *seenTracker) overlay(rec domain.Record) domain.Record {
	if !t.has.Load() {
		return rec
	}
	ref := rec.Ref()
	if !domain.IsNewDecision(rec) {
		t.mu.Lock()
		if _, ok := t.entries[ref]; ok {
			delete(t.entries, ref)
			t.has.Store(len(t.entries) > 0)
		}
		t.mu.Unlock()
		return rec
	}
	t.mu.Lock()
	at, ok := t.entries[ref]
	t.mu.Unlock()
	if !ok {
		return rec
	}
	cp := rec.Clone()
	if cp.Props == nil {
		cp.Props = map[string]any{}
	}
	cp.Props[domain.SeenAtProp] = at.UTC().Format(time.RFC3339Nano)
	return cp
}
