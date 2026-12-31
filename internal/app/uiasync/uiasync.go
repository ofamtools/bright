package uiasync

import (
	"iter"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

const (
	tailRefreshMinGap = 120 * time.Millisecond
	retryAfterError   = 2 * time.Second
)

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
// Closed/missing panes answer nil. In-process backends are read directly, from memory;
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
// background goroutine for remote daemon backends. It reports whether this call closed the pane or
// began to: not while an earlier close still runs, nor shortly after one failed.
func (s *State) ClosePane(backend mux.Backend, paneID string, onDone func()) bool {
	if s == nil {
		return backend != nil && paneID != "" && backend.Close(paneID) == nil
	}
	return s.closes.closePane(backend, paneID, onDone)
}

// MarkSeen optimistically records ref as seen at at and persists asynchronously once per ref.
// When persist fails, ref is new again, and FailedSeen moves.
func (s *State) MarkSeen(ref domain.Ref, at time.Time, persist func(domain.Ref, time.Time) error, onDone func()) bool {
	if s == nil {
		return persist == nil || persist(ref, at) == nil
	}
	return s.seen.mark(ref, at, persist, onDone)
}

// FailedSeen counts the marks that could not be saved, for caches built on Overlay.
func (s *State) FailedSeen() uint64 {
	if s == nil {
		return 0
	}
	return s.seen.failedN()
}

// OverlayRevision moves when an optimistic seen mark appears or leaves.
func (s *State) OverlayRevision() uint64 { return s.seen.version() }

func (t *seenTracker) version() uint64 { return t.revision.Load() }

// Projection captures pending marks without sharing the mutable tracker.
func (s *State) Projection() *State {
	out := New()
	s.seen.copyTo(&out.seen)
	return out
}

func (t *seenTracker) copyTo(out *seenTracker) {
	t.mu.Lock()
	defer t.mu.Unlock()
	out.entries = maps.Clone(t.entries)
	out.has.Store(len(out.entries) != 0)
	out.revision.Store(t.version())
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

// cooldown holds back what failed, so that the next frame does not try it again at once.
// Its owner guards it.
type cooldown[K comparable] struct {
	until map[K]time.Time
}

func (c *cooldown[K]) start(key K, now time.Time) {
	if c.until == nil {
		c.until = map[K]time.Time{}
	}
	c.until[key] = now.Add(retryAfterError)
}

func (c *cooldown[K]) holds(key K, now time.Time) bool {
	until, ok := c.until[key]
	if ok && !now.Before(until) {
		delete(c.until, key)
		return false
	}
	return ok
}

// tailKey is one question for lines: surfaces of one frame ask for different counts of one pane.
type tailKey struct {
	pane  string
	n     int
	clean bool
}

func (k tailKey) of(paneID string) bool { return k.pane == paneID }

type tailEntry struct {
	epoch   uint64
	lines   []string
	fetched time.Time
}

func (e tailEntry) at(epoch uint64) bool { return e.epoch == epoch && !e.fetched.IsZero() }
func (e tailEntry) value() []string      { return e.lines }

// wait is how long until these lines may be fetched again.
func (e tailEntry) wait(now time.Time) time.Duration {
	if e.fetched.IsZero() {
		return 0
	}
	return tailRefreshMinGap - now.Sub(e.fetched)
}

type tailCache struct {
	mu       sync.Mutex
	entries  map[tailKey]tailEntry
	inflight map[tailKey]bool
	wanted   map[tailKey]uint64 // the newest epoch asked for while a fetch runs
	timers   map[tailKey]bool   // a later look is planned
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
	fetch := func() ([]string, error) {
		ask := n
		if clean {
			ask += askExtra
		}
		lines, err := backend.RecentLines(paneID, ask)
		if err == nil && clean && cleanFn != nil {
			lines = cleanFn(lines, n)
		}
		return lines, err
	}
	if !backend.IsRemote() {
		lines, err := fetch()
		if err != nil {
			return nil
		}
		return lines
	}
	info, ok := LivePane(backend, paneID)
	if !ok {
		c.drop(paneID)
		return nil
	}
	key, epoch := tailKey{pane: paneID, n: n, clean: clean}, info.Epoch
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry.at(epoch) {
		return entry.value()
	}
	switch wait := entry.wait(now); {
	case c.inflight[key]:
		c.wanted[key] = epoch
	case c.timers[key]:
	case wait > 0:
		c.lookLaterLocked(key, wait, onReady)
	default:
		if c.inflight == nil {
			c.inflight, c.wanted = map[tailKey]bool{}, map[tailKey]uint64{}
		}
		c.inflight[key], c.wanted[key] = true, epoch
		go c.refresh(key, epoch, fetch, onReady)
	}
	return entry.value()
}

// refresh fetches the lines, and plans another look when the pane went on or the fetch failed.
func (c *tailCache) refresh(key tailKey, epoch uint64, fetch func() ([]string, error), onReady func()) {
	lines, err := fetch()
	c.mu.Lock()
	behind := c.wanted[key] != epoch
	delete(c.inflight, key)
	delete(c.wanted, key)
	changed := false
	if err != nil {
		c.lookLaterLocked(key, retryAfterError, onReady)
	} else {
		changed = !slices.Equal(c.entries[key].value(), lines)
		c.storeLocked(key, tailEntry{epoch: epoch, lines: lines, fetched: time.Now()})
		if behind {
			c.lookLaterLocked(key, tailRefreshMinGap, onReady)
		}
	}
	c.mu.Unlock()
	if changed && onReady != nil {
		onReady()
	}
}

// lookLaterLocked asks for a frame after wait, once for each key. That frame fetches what is
// missing, also when the pane is quiet by then and nothing else asks for a frame.
func (c *tailCache) lookLaterLocked(key tailKey, wait time.Duration, onReady func()) {
	if c.timers[key] {
		return
	}
	if c.timers == nil {
		c.timers = map[tailKey]bool{}
	}
	c.timers[key] = true
	time.AfterFunc(wait, func() {
		c.mu.Lock()
		delete(c.timers, key)
		c.mu.Unlock()
		if onReady != nil {
			onReady()
		}
	})
}

func (c *tailCache) storeLocked(key tailKey, e tailEntry) {
	if c.entries == nil {
		c.entries = map[tailKey]tailEntry{}
	}
	c.entries[key] = e
}

func (c *tailCache) drop(paneID string) {
	c.mu.Lock()
	maps.DeleteFunc(c.entries, func(key tailKey, _ tailEntry) bool { return key.of(paneID) })
	c.mu.Unlock()
}

type closeQueue struct {
	mu      sync.Mutex
	pending map[string]bool
	failed  cooldown[string]
}

func (q *closeQueue) closePane(backend mux.Backend, paneID string, onDone func()) bool {
	if backend == nil || paneID == "" {
		return false
	}
	if !backend.IsRemote() {
		return backend.Close(paneID) == nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending[paneID] || q.failed.holds(paneID, time.Now()) {
		return false
	}
	if q.pending == nil {
		q.pending = map[string]bool{}
	}
	q.pending[paneID] = true

	go func() {
		err := backend.Close(paneID)
		q.mu.Lock()
		delete(q.pending, paneID)
		if err != nil {
			q.failed.start(paneID, time.Now())
		}
		q.mu.Unlock()
		if err == nil && onDone != nil {
			onDone()
		}
	}()
	return true
}

type seenTracker struct {
	mu       sync.Mutex
	has      atomic.Bool
	failures atomic.Uint64
	revision atomic.Uint64
	entries  map[domain.Ref]time.Time
	failed   cooldown[domain.Ref]
}

func (t *seenTracker) any() bool       { return t.has.Load() }
func (t *seenTracker) failedN() uint64 { return t.failures.Load() }

func (t *seenTracker) mark(ref domain.Ref, at time.Time, persist func(domain.Ref, time.Time) error, onDone func()) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, exists := t.entries[ref]; exists || t.failed.holds(ref, time.Now()) {
		return false
	}
	if t.entries == nil {
		t.entries = map[domain.Ref]time.Time{}
	}
	t.entries[ref] = at
	t.revision.Add(1)
	t.has.Store(true)

	go func() {
		if persist != nil {
			if err := persist(ref, at); err != nil {
				t.forget(ref)
			}
		}
		if onDone != nil {
			onDone()
		}
	}()
	return true
}

// forget makes a decision new again, because that it was seen could not be saved.
func (t *seenTracker) forget(ref domain.Ref) {
	t.mu.Lock()
	delete(t.entries, ref)
	t.has.Store(len(t.entries) > 0)
	t.failed.start(ref, time.Now())
	t.failures.Add(1)
	t.revision.Add(1)
	t.mu.Unlock()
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
			t.revision.Add(1)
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
