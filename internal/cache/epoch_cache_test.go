package cache

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// contract is all that the cache offers, no more and no less.
type contract interface {
	Get(key CacheKey, now []Epoch) (RecordList, bool)
	GetOrLoad(ctx context.Context, key CacheKey, scopes []Scope, load LoadFunc) Loaded[RecordList]
	Invalidate(scopes ...Scope)
	Pin(key CacheKey) (release func())
	Stats() CacheStats
	Evict(maxEntries int)
	Reset()
	Close() error
}

var _ contract = (*EpochCache)(nil)

func listOf(epoch int64, ids ...string) LoadFunc {
	return func(context.Context) (RecordList, error) {
		out := RecordList{Epoch: Epoch{Number: epoch}}
		for _, id := range ids {
			out.Records = append(out.Records, domain.Record{Kind: "task", ID: id})
		}
		return out, nil
	}
}

func put(t *testing.T, c *EpochCache, key CacheKey, epoch int64, scopes ...Scope) {
	t.Helper()
	if got := c.GetOrLoad(t.Context(), key, scopes, listOf(epoch, string(key))); got.State != Ready || got.Err != nil {
		t.Fatalf("%s: %+v", key, got)
	}
}

func kept(c *EpochCache, keys ...CacheKey) (out []CacheKey) {
	for _, key := range keys {
		if _, ok := c.Get(key, nil); ok {
			out = append(out, key)
		}
	}
	return out
}

func TestTheContractHasEightMethods(t *testing.T) {
	if n := reflect.TypeFor[*EpochCache]().NumMethod(); n != 8 {
		t.Errorf("EpochCache has %d methods, want 8", n)
	}
}

func TestAListIsReadOnce(t *testing.T) {
	c, reads := NewEpochCache(4), 0
	for range 3 {
		got := c.GetOrLoad(t.Context(), "open", []Scope{"task"}, func(ctx context.Context) (RecordList, error) {
			reads++
			return listOf(1, "a", "b")(ctx)
		})
		if got.State != Ready || len(got.Value.Records) != 2 {
			t.Fatalf("got %+v", got)
		}
	}
	if _, ok := c.Get("other", nil); ok || reads != 1 {
		t.Errorf("read %d times, other there: %v", reads, ok)
	}
	if got, want := c.Stats(), (CacheStats{Entries: 1, Hits: 2, Misses: 2}); got != want {
		t.Errorf("stats %+v, want %+v", got, want)
	}
}

func TestOnlyItsOwnScopesMakeAListOld(t *testing.T) {
	c := NewEpochCache(4)
	put(t, c, "tasks", 5, "task", "tracks")
	put(t, c, "lanes", 5, "lane")
	for _, tc := range []struct {
		now  []Epoch
		want bool
	}{
		{nil, true}, {[]Epoch{{"task", 5}}, true}, {[]Epoch{{"task", 6}}, false}, {[]Epoch{{"task", 5}, {"tracks", 6}}, false}, {[]Epoch{{"lane", 9}}, true},
	} {
		if _, ok := c.Get("tasks", tc.now); ok != tc.want {
			t.Errorf("with %v the list is there: %v, want %v", tc.now, ok, tc.want)
		}
	}
	c.Invalidate("tracks", "nothing")
	if got := kept(c, "tasks", "lanes"); !slices.Equal(got, []CacheKey{"lanes"}) {
		t.Errorf("after the change these are left: %v", got)
	}
	put(t, c, "tasks", 6, "task")
	if _, ok := c.Get("tasks", []Epoch{{"task", 6}}); !ok {
		t.Error("the list was not read again")
	}
}

func TestTheListThatWasNotUsedTheLongestGoesFirst(t *testing.T) {
	c := NewEpochCache(2)
	release := c.Pin("pinned") // before it is there
	put(t, c, "pinned", 1, "task")
	put(t, c, "a", 1, "task")
	put(t, c, "b", 1, "task")
	kept(c, "a")
	put(t, c, "c", 1, "task")
	if got := kept(c, "pinned", "a", "b", "c"); !slices.Equal(got, []CacheKey{"pinned", "a", "c"}) {
		t.Fatalf("left: %v", got)
	}
	c.Evict(0)
	if got := kept(c, "pinned", "a", "c"); !slices.Equal(got, []CacheKey{"pinned"}) {
		t.Fatalf("only the pinned one stays, left: %v", got)
	}
	if got := c.Stats(); got.Pinned != 1 || got.Evicted != 3 {
		t.Errorf("stats %+v", got)
	}
	again := c.Pin("pinned")
	release()
	release() // the second time it does nothing
	if c.Evict(0); len(kept(c, "pinned")) != 1 {
		t.Error("a list went that somebody still pins")
	}
	again()
	if c.Evict(0); len(kept(c, "pinned")) != 0 {
		t.Error("a list stayed that nobody pins")
	}
}

func TestAFailedReadingKeepsTheLastList(t *testing.T) {
	c, broken := NewEpochCache(2), errors.New("broken")
	fail := func(context.Context) (RecordList, error) { return RecordList{}, broken }
	if got := c.GetOrLoad(t.Context(), "a", []Scope{"task"}, fail); got.State != Failed || !errors.Is(got.Err, broken) {
		t.Errorf("got %+v", got)
	}
	put(t, c, "a", 1, "task")
	c.Invalidate("task")
	if got := c.GetOrLoad(t.Context(), "a", []Scope{"task"}, fail); got.State != Failed || len(got.Value.Records) != 1 {
		t.Errorf("got %+v, want the last list with the error", got)
	}
	func() {
		defer func() { _ = recover() }()
		c.GetOrLoad(t.Context(), "a", nil, func(context.Context) (RecordList, error) { panic("x") })
	}()
	put(t, c, "a", 2, "task") // nobody waits for the one that broke off
}

func TestAChangeWhileAListIsReadIsNotLost(t *testing.T) {
	c := NewEpochCache(2)
	got := c.GetOrLoad(t.Context(), "a", []Scope{"task"}, func(ctx context.Context) (RecordList, error) {
		c.Invalidate("task")
		return listOf(1, "old")(ctx)
	})
	if got.State != Stale || len(got.Value.Records) != 1 || len(kept(c, "a")) != 0 {
		t.Errorf("got %+v, kept %v", got, kept(c, "a"))
	}
}

func TestResetAndClose(t *testing.T) {
	c := NewEpochCache(2)
	put(t, c, "a", 1, "task")
	c.Reset()
	if got := c.Stats(); got != (CacheStats{}) {
		t.Errorf("after a reset: %+v", got)
	}
	put(t, c, "a", 1, "task")
	if c.Close() != nil || c.Close() != nil || len(kept(c, "a")) != 0 {
		t.Error("the closed cache still has a list")
	}
	if got := c.GetOrLoad(t.Context(), "a", nil, listOf(1)); got.State != Failed || !errors.Is(got.Err, ErrClosed) {
		t.Errorf("a closed cache answered %+v", got)
	}
}

func TestCallersShareOneReading(t *testing.T) {
	c := NewEpochCache(2)
	var reads atomic.Int32
	begun, goOn := make(chan struct{}), make(chan struct{})
	load := func(ctx context.Context) (RecordList, error) {
		if reads.Add(1) == 1 {
			close(begun)
		}
		<-goOn
		return listOf(1, "a")(ctx)
	}
	var all sync.WaitGroup
	ask := func() {
		if got := c.GetOrLoad(t.Context(), "a", []Scope{"task"}, load); got.State != Ready || len(got.Value.Records) != 1 {
			t.Errorf("got %+v", got)
		}
	}
	all.Go(ask)
	<-begun
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if got := c.GetOrLoad(gone, "a", []Scope{"task"}, load); !errors.Is(got.Err, context.Canceled) {
		t.Errorf("one that gave up got %+v", got)
	}
	for range 8 {
		all.Go(ask)
	}
	close(goOn)
	all.Wait()
	if n := reads.Load(); n != 1 {
		t.Errorf("the list was read %d times", n)
	}
}

// For go test -race: every method from many goroutines.
func TestConcurrentUse(t *testing.T) {
	c := NewEpochCache(3)
	var all sync.WaitGroup
	for worker := range 8 {
		all.Go(func() {
			for i := range 200 {
				key, scope := CacheKey(fmt.Sprint(i%7)), Scope(fmt.Sprint(i%3))
				release := c.Pin(key)
				if got := c.GetOrLoad(t.Context(), key, []Scope{scope}, listOf(int64(i), string(key))); len(got.Value.Records) != 1 {
					t.Errorf("%s: %+v", key, got)
				}
				c.Get(key, []Epoch{{scope, int64(i)}})
				if i%5 == worker%5 {
					c.Invalidate(scope)
				}
				release()
				c.Stats()
			}
			c.Evict(1)
		})
	}
	all.Wait()
	if got := c.Stats(); got.Entries > 3 || got.Pinned != 0 {
		t.Errorf("the cache grew over its limit: %+v", got)
	}
}
