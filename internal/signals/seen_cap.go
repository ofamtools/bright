package signals

import (
	"context"
	"strings"
	"time"
)

const (
	// SettingSeenMaxEntries caps the number of deduplication keys retained in
	// Extractor.seen before evicting the oldest entries (FIFO).
	SettingSeenMaxEntries = "signals.seen_max_entries"
	defaultSeenMaxEntries = 4096
)

// seenSet is a bounded FIFO string set with O(1) lookup and amortized O(1) eviction.
// Strictly encapsulated: zero exported fields.
type seenSet struct {
	items map[string]struct{}
	order []string
	head  int
}

func newSeenSet() seenSet {
	return seenSet{items: make(map[string]struct{})}
}

func (s *seenSet) has(key string) bool {
	if s.items == nil {
		return false
	}
	_, ok := s.items[key]
	return ok
}

func (s *seenSet) add(key string, limit int) {
	if s.items == nil {
		s.items = make(map[string]struct{})
	}
	if _, exists := s.items[key]; exists {
		s.trim(limit)
		return
	}
	s.items[key] = struct{}{}
	s.order = append(s.order, key)
	s.trim(limit)
}

func (s *seenSet) remove(key string) {
	if s.items == nil {
		return
	}
	delete(s.items, key)
}

func (s *seenSet) len() int {
	return len(s.items)
}

func (s *seenSet) trim(limit int) {
	if limit <= 0 {
		limit = defaultSeenMaxEntries
	}
	for len(s.items) > limit && s.head < len(s.order) {
		old := s.order[s.head]
		s.order[s.head] = ""
		s.head++
		delete(s.items, old)
	}
	if s.head > 0 && (s.head >= len(s.order)/2 || s.head >= limit) {
		live := make([]string, 0, len(s.items))
		for _, k := range s.order[s.head:] {
			if _, ok := s.items[k]; ok {
				live = append(live, k)
			}
		}
		s.order = live
		s.head = 0
	}
}

func (l *paneLocks) prune(live map[string]struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for paneID, mu := range l.panes {
		if _, ok := live[paneID]; ok {
			continue
		}
		if mu.TryLock() {
			delete(l.panes, paneID)
			mu.Unlock()
		}
	}
}

func (l *paneLocks) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.panes)
}

// seenMaxEntries reads `setting:signals.seen_max_entries` (default 4096).
func (e *Extractor) seenMaxEntries(ctx context.Context) int {
	if e.store == nil {
		return defaultSeenMaxEntries
	}
	n := e.store.SettingInt(ctx, SettingSeenMaxEntries, defaultSeenMaxEntries)
	if n <= 0 {
		return defaultSeenMaxEntries
	}
	return n
}

// SeenCount reports the current number of entries retained in the Extractor's seen cache.
func (e *Extractor) SeenCount() int {
	e.mu.Lock()
	n := e.seen.len()
	e.mu.Unlock()
	return n
}

// PrunePanes evicts per-pane state for any pane ID not present in live. The time of a hook stays
// for hookGrace: the list of panes may be older than the hook of a pane that was just opened, and
// without that time the screen would undo the status that the hook gave.
func (e *Extractor) PrunePanes(live map[string]struct{}, hookGrace time.Duration) {
	now := e.now()
	e.mu.Lock()
	for rk := range e.recent {
		paneID, _, _ := strings.Cut(rk, "\x00")
		if _, ok := live[paneID]; !ok {
			delete(e.recent, rk)
		}
	}
	for paneID, at := range e.lastHook {
		if _, ok := live[paneID]; !ok && now.Sub(at) > hookGrace {
			delete(e.lastHook, paneID)
		}
	}
	e.mu.Unlock()
	e.hookPanes.prune(live)
	e.turnWrites.prune(live)
}
