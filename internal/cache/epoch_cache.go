// Package cache keeps lists of records that were read once, until what they were made of changes.
package cache

import (
	"context"
	"errors"
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

type (
	// CacheKey names one list, so that equal questions share one answer.
	CacheKey string
	// Scope is what a list is made of: a noun, a relation or one record.
	Scope string
)

// Epoch is how far a scope is. The numbers of all scopes come from one counter, the store's.
type Epoch struct {
	Scope  Scope
	Number int64
}

// RecordList is an answer, and the epoch at which it was read. Nobody changes it once it is read.
type RecordList struct {
	Records []domain.Record
	Epoch   Epoch
}

// LoadFunc reads a list that is not in memory.
type LoadFunc func(context.Context) (RecordList, error)

// LoadState says what a Loaded value is worth.
type LoadState uint8

const (
	Loading LoadState = iota // nothing was read yet
	Stale                    // it changed while it was read, so the next one asks again
	Ready
	Failed // Value is the last one that was read, if there is one
)

// Loaded is a value together with how the reading went.
type Loaded[T any] struct {
	Value T
	State LoadState
	Err   error
}

// CacheStats counts what the cache holds now, and what happened since it was made or reset.
type CacheStats struct{ Entries, Pinned, Hits, Misses, Evicted int }

// ErrClosed is the answer of a cache that was closed.
var ErrClosed = errors.New("the cache is closed")

var errBrokeOff = errors.New("the reading of the list broke off")

// EpochCache holds at most limit lists that nobody pinned, and drops the one that was not asked
// for the longest. Any goroutine can use it, and it never holds its lock while a list is read.
type EpochCache struct {
	limit int

	mu      sync.Mutex
	entries map[CacheKey]*entry
	flights map[CacheKey]*flight
	pins    map[CacheKey]int
	clock   uint64 // moves with every use
	stats   CacheStats
	closed  bool
}

// NewEpochCache makes an empty cache. A limit below 1 keeps only what is pinned.
func NewEpochCache(limit int) *EpochCache {
	return &EpochCache{
		limit: max(0, limit), entries: map[CacheKey]*entry{}, flights: map[CacheKey]*flight{}, pins: map[CacheKey]int{},
	}
}

// Get is a list from memory. It is missing when one of its scopes was invalidated, or when now
// says that one of them has moved on since the list was read.
func (c *EpochCache) Get(key CacheKey, now []Epoch) (RecordList, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fresh(key, now)
}

// GetOrLoad is a list from memory, or else the one that load reads. Callers that ask for the same
// list at the same time share one reading.
func (c *EpochCache) GetOrLoad(ctx context.Context, key CacheKey, scopes []Scope, load LoadFunc) (got Loaded[RecordList]) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return Loaded[RecordList]{State: Failed, Err: ErrClosed}
	}
	if list, ok := c.fresh(key, nil); ok {
		c.mu.Unlock()
		return Loaded[RecordList]{Value: list, State: Ready}
	}
	if f, ok := c.flights[key]; ok {
		c.mu.Unlock()
		got = f.wait(ctx)
		if gaveUp(got.Err) && ctx.Err() == nil { // the one who read it gave up, this one did not
			return c.GetOrLoad(ctx, key, scopes, load)
		}
		return got
	}
	f := newFlight(scopes)
	c.flights[key] = f
	c.mu.Unlock()

	got = Loaded[RecordList]{State: Failed, Err: errBrokeOff}
	defer func() { got = c.land(key, f, got) }() // also when load panics, so that nobody waits forever
	list, err := load(ctx)
	got = Loaded[RecordList]{Value: list, State: Ready, Err: err}
	if err != nil {
		got.State = Failed
	}
	return got
}

// Invalidate makes every list of these scopes be read again. One that is being read right now
// goes to those who wait for it, and is not kept.
func (c *EpochCache) Invalidate(scopes ...Scope) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.madeOf(scopes) {
			e.expire()
		}
	}
	for key, f := range c.flights {
		if f.madeOf(scopes) {
			delete(c.flights, key)
		}
	}
}

// Pin keeps a list, also one that is not read yet, however long nobody asks for it. It can still
// be invalidated. release takes the pin off, once.
func (c *EpochCache) Pin(key CacheKey) (release func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pins[key]++
	return sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.pins[key]--; c.pins[key] <= 0 {
			delete(c.pins, key)
			c.shrink(c.limit)
		}
	})
}

// Stats counts the entries that are pinned, not the pins.
func (c *EpochCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.stats
	out.Entries = len(c.entries)
	for key := range c.entries {
		if c.pins[key] > 0 {
			out.Pinned++
		}
	}
	return out
}

// Evict drops the lists that were not asked for the longest, until maxEntries are left besides
// the pinned ones.
func (c *EpochCache) Evict(maxEntries int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shrink(max(0, maxEntries))
}

// Reset forgets every list and starts to count anew. The pins stay with those who hold them.
func (c *EpochCache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forget()
	c.stats = CacheStats{}
}

// Close forgets every list and reads no more. Closing twice does no harm.
func (c *EpochCache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forget()
	c.closed = true
	return nil
}

// forget is called with the lock held, as fresh and shrink are.
func (c *EpochCache) forget() {
	clear(c.entries)
	clear(c.flights)
}

func (c *EpochCache) fresh(key CacheKey, now []Epoch) (RecordList, bool) {
	e, ok := c.entries[key]
	if !ok || !e.holds(now) {
		c.stats.Misses++
		return RecordList{}, false
	}
	c.stats.Hits++
	c.clock++
	return e.use(c.clock), true
}

// land keeps what a flight brought and gives it to those who wait. When something invalidated it
// on the way, the flight is not known any more: then the list is stale, and is not kept.
func (c *EpochCache) land(key CacheKey, f *flight, got Loaded[RecordList]) Loaded[RecordList] {
	c.mu.Lock()
	defer c.mu.Unlock()
	known := c.flights[key] == f
	if known {
		delete(c.flights, key)
	}
	got.Value.Records = slices.Clip(got.Value.Records) // an append of a reader makes a copy
	switch last := c.entries[key]; {
	case got.State == Failed:
		got.Value = RecordList{}
		if last != nil {
			got.Value = last.value()
		}
	case !known:
		got.State = Stale
	default:
		c.clock++
		c.entries[key] = newEntry(got.Value, f.madeFrom(), c.clock)
		c.shrink(c.limit)
	}
	f.end(got)
	return got
}

func (c *EpochCache) shrink(limit int) {
	var loose []CacheKey
	for key := range c.entries {
		if c.pins[key] == 0 {
			loose = append(loose, key)
		}
	}
	if len(loose) <= limit {
		return
	}
	slices.SortFunc(loose, func(x, y CacheKey) int { return c.entries[x].compareUse(c.entries[y]) })
	for _, key := range loose[:len(loose)-limit] {
		delete(c.entries, key)
		c.stats.Evicted++
	}
}
