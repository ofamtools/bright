package daemon

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestUsageRefresherStartupPeriodicAndDisable(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(st, filepathJoinTemp(t))

	// Default setting is 5 minutes.
	if got := srv.usageRefreshInterval(ctx); got != 5*time.Minute {
		t.Fatalf("default usageRefreshInterval = %v, want 5m", got)
	}

	// Setting 0 disables periodic refresh.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.UsageRefreshIntervalSetting}, "value", 0); err != nil {
		t.Fatal(err)
	}
	if got := srv.usageRefreshInterval(ctx); got != 0 {
		t.Fatalf("disabled usageRefreshInterval = %v, want 0", got)
	}

	// Run refresher loop directly with fast intervals: fires on startup and ticks repeatedly.
	var calls atomic.Int32
	rctx, cancel := context.WithCancel(ctx)
	u := &usageRefresher{cancel: cancel, ended: make(chan struct{})}
	go u.run(rctx, 5*time.Millisecond, 5*time.Millisecond,
		func(context.Context) time.Duration { return 10 * time.Millisecond },
		func(context.Context) error { calls.Add(1); return nil },
	)

	deadline := time.Now().Add(time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	u.stop()
	if calls.Load() < 2 {
		t.Fatalf("expected >= 2 background refreshes (startup + tick), got %d", calls.Load())
	}

	// When interval returns 0, refresher must NOT call refreshFn.
	var disabledCalls atomic.Int32
	dctx, dcancel := context.WithCancel(ctx)
	du := &usageRefresher{cancel: dcancel, ended: make(chan struct{})}
	go du.run(dctx, 5*time.Millisecond, 10*time.Millisecond,
		func(context.Context) time.Duration { return 0 },
		func(context.Context) error { disabledCalls.Add(1); return nil },
	)
	time.Sleep(35 * time.Millisecond)
	du.stop()
	if disabledCalls.Load() != 0 {
		t.Fatalf("expected 0 refreshes when disabled, got %d", disabledCalls.Load())
	}
}

func filepathJoinTemp(t *testing.T) string {
	t.Helper()
	return t.TempDir() + "/daemon.sock"
}
