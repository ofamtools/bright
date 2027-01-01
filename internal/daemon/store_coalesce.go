package daemon

import (
	"context"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/mux"
)

const (
	// SettingStoreBroadcastCoalesceMs controls the leading+trailing coalescing window
	// for daemon "store" push events (0 disables coalescing).
	SettingStoreBroadcastCoalesceMs = "daemon.store_broadcast_coalesce_ms"
	defaultStoreBroadcastCoalesceMs = 25
)

// storeCoalescer coalesces bursts of store-change broadcasts using a leading+trailing window.
// Strictly encapsulated: zero exported fields.
type storeCoalescer struct {
	mu      sync.Mutex
	window  time.Duration
	last    time.Time
	pending bool
	stopped bool
	timer   *time.Timer
	emit    func()
}

func newStoreCoalescer(window time.Duration, emit func()) *storeCoalescer {
	if window < 0 {
		window = 0
	}
	return &storeCoalescer{window: window, emit: emit}
}

func (c *storeCoalescer) setWindow(window time.Duration) {
	if c == nil {
		return
	}
	if window < 0 {
		window = 0
	}
	c.mu.Lock()
	c.window = window
	c.mu.Unlock()
}

func (c *storeCoalescer) trigger() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	win := c.window
	if win <= 0 {
		c.last = time.Now()
		c.pending = false
		if c.timer != nil {
			c.timer.Stop()
			c.timer = nil
		}
		emit := c.emit
		c.mu.Unlock()
		if emit != nil {
			emit()
		}
		return
	}
	now := time.Now()
	if c.timer == nil && (c.last.IsZero() || now.Sub(c.last) >= win) {
		c.last = now
		emit := c.emit
		c.mu.Unlock()
		if emit != nil {
			emit()
		}
		return
	}
	c.pending = true
	if c.timer == nil {
		delay := win - now.Sub(c.last)
		if delay < time.Millisecond {
			delay = time.Millisecond
		}
		c.timer = time.AfterFunc(delay, c.fire)
	}
	c.mu.Unlock()
}

func (c *storeCoalescer) fire() {
	c.mu.Lock()
	c.timer = nil
	if c.stopped || !c.pending {
		c.mu.Unlock()
		return
	}
	c.pending = false
	c.last = time.Now()
	emit := c.emit
	c.mu.Unlock()
	if emit != nil {
		emit()
	}
}

func (c *storeCoalescer) stop() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.stopped = true
	c.pending = false
	t := c.timer
	c.timer = nil
	c.mu.Unlock()
	if t != nil {
		t.Stop()
	}
}

func (s *Server) storeBroadcastCoalesceWindow() time.Duration {
	if s == nil || s.store == nil {
		return defaultStoreBroadcastCoalesceMs * time.Millisecond
	}
	ms := s.store.SettingInt(context.Background(), SettingStoreBroadcastCoalesceMs, defaultStoreBroadcastCoalesceMs)
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

func (s *Server) syncStoreCoalesceWindow() {
	if s == nil || s.storePush == nil {
		return
	}
	s.storePush.setWindow(s.storeBroadcastCoalesceWindow())
}

func (s *Server) broadcastStore() {
	if s == nil {
		return
	}
	if s.storePush != nil {
		s.storePush.trigger()
		return
	}
	s.broadcast(pushEvent{Event: "store"})
}

func (s *Server) pruneSignalPanes(panes []mux.PaneInfo) {
	if s == nil {
		return
	}
	live := make(map[string]struct{}, len(panes))
	for _, p := range panes {
		live[p.ID] = struct{}{}
	}
	if s.signals != nil {
		s.signals.PrunePanes(live, recentHook)
	}
	if s.settler != nil {
		s.settler.PrunePanes(live)
	}
}
