package scheduler

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func waitForScans(t *testing.T, eng *Engine, want int64, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if eng.scanCount() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for scanCount >= %d (got %d)", want, eng.scanCount())
}

func TestWakeupOnScheduleCreateAndUpdate(t *testing.T) {
	ctx := t.Context()
	st := openTestStore(t)

	fired := make(chan string, 4)
	eng := NewEngine(st, func(_ context.Context, actionID string, args map[string]any) (any, error) {
		fired <- actionID + ":" + domain.FormatValue(args["prompt"])
		return actionID, nil
	})
	eng.Start()
	defer func() {
		if !eng.StopWithin(time.Second) {
			t.Errorf("StopWithin timed out")
		}
	}()
	waitForScans(t, eng, 1, time.Second)

	// (a1) Creating an immediately due schedule wakes via Store.Subscribe without waiting for safetyInterval.
	start := time.Now()
	if _, err := st.Create(ctx, "schedule", "sched-create", map[string]any{
		"title":        "Wake on create",
		"enabled":      true,
		"everySeconds": 3600,
		"maxRuns":      1,
		"action":       "turn.create",
		"prompt":       "created",
	}); err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	select {
	case got := <-fired:
		if got != "turn.create:created" {
			t.Fatalf("unexpected fire payload %q", got)
		}
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("create wakeup took too long (%v); expected immediate subscribe wake", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatalf("scheduler did not wake on schedule create")
	}

	// (a2) Updating a disabled schedule to enabled wakes immediately via Store.Subscribe.
	if _, err := st.Create(ctx, "schedule", "sched-update", map[string]any{
		"title":        "Wake on update",
		"enabled":      false,
		"everySeconds": 3600,
		"maxRuns":      1,
		"action":       "turn.create",
		"prompt":       "updated",
	}); err != nil {
		t.Fatalf("create disabled schedule: %v", err)
	}
	select {
	case got := <-fired:
		t.Fatalf("disabled schedule should not fire, got %q", got)
	case <-time.After(60 * time.Millisecond):
	}

	start = time.Now()
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "schedule", ID: "sched-update"}, "enabled", true); err != nil {
		t.Fatalf("enable schedule: %v", err)
	}
	select {
	case got := <-fired:
		if got != "turn.create:updated" {
			t.Fatalf("unexpected fire payload %q", got)
		}
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("update wakeup took too long (%v); expected immediate subscribe wake", elapsed)
		}
	case <-time.After(time.Second):
		t.Fatalf("scheduler did not wake on schedule update")
	}
}

func TestWakeupIdleDoesNotPollEverySecond(t *testing.T) {
	ctx := t.Context()
	st := openTestStore(t)

	// Schedule far in the future so scheduler should sleep until safetyInterval (30s).
	if _, err := st.Create(ctx, "schedule", "sched-future", map[string]any{
		"title":        "Far future",
		"enabled":      true,
		"everySeconds": 3600,
		"nextRunAt":    time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"action":       "turn.create",
	}); err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	eng := NewEngine(st, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		return actionID, nil
	})
	eng.Start()
	defer func() {
		if !eng.StopWithin(time.Second) {
			t.Errorf("StopWithin timed out")
		}
	}()
	waitForScans(t, eng, 1, time.Second)
	baseline := eng.scanCount()

	// Wait > 1.3s: an old 1-second ticker would poll at least once; event-driven scheduler stays completely idle.
	time.Sleep(1300 * time.Millisecond)
	if got := eng.scanCount(); got != baseline {
		t.Fatalf("idle scheduler polled store during 1.3s window: scans went from %d to %d", baseline, got)
	}
}

func TestWakeupDueScheduleFiresOnTime(t *testing.T) {
	ctx := t.Context()
	st := openTestStore(t)

	firedAt := make(chan time.Time, 2)
	eng := NewEngine(st, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		firedAt <- time.Now().UTC()
		return actionID, nil
	})
	eng.Start()
	defer func() {
		if !eng.StopWithin(time.Second) {
			t.Errorf("StopWithin timed out")
		}
	}()
	waitForScans(t, eng, 1, time.Second)

	dueAt := time.Now().UTC().Add(220 * time.Millisecond)
	if _, err := st.Create(ctx, "schedule", "sched-timed", map[string]any{
		"title":        "Timed schedule",
		"enabled":      true,
		"everySeconds": 60,
		"maxRuns":      1,
		"nextRunAt":    dueAt.Format(time.RFC3339Nano),
		"action":       "turn.create",
	}); err != nil {
		t.Fatalf("create timed schedule: %v", err)
	}

	select {
	case at := <-firedAt:
		if at.Before(dueAt.Add(-5 * time.Millisecond)) {
			t.Fatalf("schedule fired early: at=%v dueAt=%v", at, dueAt)
		}
		if lag := at.Sub(dueAt); lag > 500*time.Millisecond {
			t.Fatalf("schedule fired too late: lag=%v", lag)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed schedule did not fire on time")
	}
	eng.StopWithin(time.Second) // the action has begun; the run is saved at the end of the tick

	rec, err := st.Get(ctx, domain.Ref{Kind: "schedule", ID: "sched-timed"})
	if err != nil {
		t.Fatalf("get schedule: %v", err)
	}
	if rec.IntProp("runCount") != 1 || rec.BoolProp("enabled") {
		t.Fatalf("expected runCount=1 enabled=false, got runCount=%d enabled=%v", rec.IntProp("runCount"), rec.BoolProp("enabled"))
	}
}
