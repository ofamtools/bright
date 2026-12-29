package uiasync

import (
	"errors"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// remote is a daemon with one pane. Its lines say of which epoch they are, and how many were asked.
type remote struct {
	mux.Backend
	epoch  atomic.Uint64
	closes atomic.Int32
	err    error
}

func (r *remote) IsRemote() bool { return true }
func (r *remote) Get(id string) (mux.PaneInfo, bool) {
	return mux.PaneInfo{ID: id, Epoch: r.epoch.Load()}, true
}
func (r *remote) RecentLines(_ string, n int) ([]string, error) {
	epoch := r.epoch.Load()
	time.Sleep(10 * time.Millisecond)
	return []string{strconv.Itoa(int(epoch)), strconv.Itoa(n)}, r.err
}
func (r *remote) Close(string) error { r.closes.Add(1); return r.err }

func TestTailCatchesUpAfterABurst(t *testing.T) {
	for name, pause := range map[string]time.Duration{"while a fetch runs": time.Millisecond, "right after a fetch": 20 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, r := New(), &remote{}
				var three, six []string
				dirty := make(chan struct{}, 1)
				markDirty := func() {
					select {
					case dirty <- struct{}{}:
					default:
					}
				}
				draw := func() {
					three = s.RecentLines(r, "p", 3, false, 0, nil, markDirty)
					six = s.RecentLines(r, "p", 6, false, 0, nil, markDirty)
				}
				r.epoch.Store(1)
				draw()
				time.Sleep(pause)
				r.epoch.Store(2)
				draw() // the last output of the pane, nothing asks for a frame after it
				for idle := false; !idle; {
					select {
					case <-dirty:
						draw()
					case <-time.After(time.Second):
						idle = true
					}
				}
				if !slices.Equal(three, []string{"2", "3"}) || !slices.Equal(six, []string{"2", "6"}) {
					t.Fatalf("tails = %v and %v, want those of epoch 2 with 3 and 6 lines", three, six)
				}
			})
		})
	}
}

func TestFailedCloseWaitsBeforeTheNextTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, r, frames := New(), &remote{err: errors.New("no")}, 0
		closePane := func() bool { return s.ClosePane(r, "p", func() { frames++ }) }
		if !closePane() || closePane() {
			t.Fatal("want one close, and none while it runs")
		}
		synctest.Wait()
		if closePane() || frames != 0 {
			t.Fatalf("a failed close was tried again at once, or asked for %d frames", frames)
		}
		time.Sleep(retryAfterError)
		if !closePane() {
			t.Fatal("not tried again after the wait")
		}
		synctest.Wait()
		if got := r.closes.Load(); got != 2 {
			t.Fatalf("closes = %d, want 2", got)
		}
	})
}

func TestDecisionIsNewAgainWhenSeenIsNotSaved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, ref := New(), domain.Ref{Kind: "decision", ID: "d"}
		fail := func(domain.Ref, time.Time) error { return errors.New("locked") }
		if !s.MarkSeen(ref, time.Now(), fail, nil) {
			t.Fatal("not marked")
		}
		synctest.Wait()
		if s.seen.any() || s.FailedSeen() != 1 {
			t.Fatal("the decision stays hidden though it was not saved")
		}
		if s.MarkSeen(ref, time.Now(), fail, nil) {
			t.Fatal("tried again at once")
		}
		time.Sleep(retryAfterError)
		if !s.MarkSeen(ref, time.Now(), func(domain.Ref, time.Time) error { return nil }, nil) {
			t.Fatal("not tried again after the wait")
		}
		synctest.Wait()
		if !s.seen.any() {
			t.Fatal("a saved mark was forgotten")
		}
	})
}
