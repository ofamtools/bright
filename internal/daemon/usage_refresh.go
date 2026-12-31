package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	usageRefreshFirst      = 3 * time.Second
	usageRefreshDefaultMin = 5
	usageRefreshPollOff    = time.Minute
	usageRefreshTimeout    = 15 * time.Second
)

// usageRefresher periodically refreshes cached provider_usage records in SQLite
// in the background so the Usage dashboard always shows live values without manual refreshes.
type usageRefresher struct {
	cancel context.CancelFunc
	ended  chan struct{}
}

func (s *Server) startUsageRefresher() *usageRefresher {
	return s.startUsageRefresherWith(usageRefreshFirst, usageRefreshPollOff)
}

func (s *Server) startUsageRefresherWith(firstDelay, offPoll time.Duration) *usageRefresher {
	ctx, cancel := context.WithCancel(context.Background())
	u := &usageRefresher{cancel: cancel, ended: make(chan struct{})}
	go u.run(ctx, firstDelay, offPoll, s.usageRefreshInterval, s.runUsageRefreshOnce)
	return u
}

func (s *Server) usageRefreshInterval(ctx context.Context) time.Duration {
	rec, err := s.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.UsageRefreshIntervalSetting})
	if err != nil {
		return usageRefreshDefaultMin * time.Minute
	}
	raw := strings.TrimSpace(rec.StringProp("value"))
	if raw == "" {
		return usageRefreshDefaultMin * time.Minute
	}
	mins, err := strconv.Atoi(raw)
	if err != nil || mins < 0 {
		return usageRefreshDefaultMin * time.Minute
	}
	if mins == 0 {
		return 0
	}
	return time.Duration(mins) * time.Minute
}

func (s *Server) runUsageRefreshOnce(ctx context.Context) error {
	if !s.work.begin() {
		return context.Canceled
	}
	defer s.work.end()
	rctx, cancel := context.WithTimeout(ctx, usageRefreshTimeout)
	defer cancel()
	_, err := s.dispatcher.Execute(rctx, "usage.refresh", nil)
	return err
}

func (u *usageRefresher) run(
	ctx context.Context,
	firstDelay, offPoll time.Duration,
	intervalFn func(context.Context) time.Duration,
	refreshFn func(context.Context) error,
) {
	defer close(u.ended)
	wait := firstDelay
	for {
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		interval := intervalFn(ctx)
		if interval <= 0 {
			wait = offPoll
			continue
		}
		if err := refreshFn(ctx); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			fmt.Fprintf(os.Stderr, "mabuchii daemon: usage auto-refresh: %v\n", err)
		}
		wait = interval
	}
}

func (u *usageRefresher) stop() {
	if u == nil {
		return
	}
	u.cancel()
	<-u.ended
}

func (s *Server) stopUsageRefresher() {
	s.mu.Lock()
	u := s.usage
	s.usage = nil
	s.mu.Unlock()
	u.stop()
}
