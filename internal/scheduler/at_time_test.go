package scheduler

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/scheduler/dailyat"
	"ofam.dev/mabuchii/internal/store"
)

func TestNextDailyAtAndWallClockBootstrap(t *testing.T) {
	loc := time.Local
	before := time.Date(2026, 12, 28, 3, 30, 0, 0, loc)
	next, ok := dailyat.Next("04:00", before)
	if !ok {
		t.Fatalf("expected valid 04:00")
	}
	wantSameDay := time.Date(2026, 12, 28, 4, 0, 0, 0, loc).UTC()
	if !next.Equal(wantSameDay) {
		t.Fatalf("dailyat.Next before 04:00 = %s, want %s", next, wantSameDay)
	}

	after := time.Date(2026, 12, 28, 4, 0, 0, 0, loc)
	next2, ok := dailyat.Next("04:00", after)
	if !ok {
		t.Fatalf("expected valid 04:00 after firing")
	}
	wantNextDay := time.Date(2026, 12, 29, 4, 0, 0, 0, loc).UTC()
	if !next2.Equal(wantNextDay) {
		t.Fatalf("dailyat.Next at 04:00 = %s, want %s", next2, wantNextDay)
	}

	if _, ok := dailyat.Next("25:99", before); ok {
		t.Fatalf("expected invalid atTime rejected")
	}

	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	fired := 0
	eng := NewEngine(st, func(_ context.Context, _ string, _ map[string]any) (any, error) {
		fired++
		return nil, nil
	})
	_, _ = st.Create(ctx, "schedule", "sched-daily", map[string]any{
		"title":   "Nightly",
		"enabled": true,
		"atTime":  "04:00",
		"action":  "pane.archive_done",
	})

	// Bootstrap at 03:30 should NOT fire early; it sets nextRunAt to 04:00 today.
	eng.TickOnce(ctx, before.UTC())
	if fired != 0 {
		t.Fatalf("expected 0 fires on bootstrap, got %d", fired)
	}
	rec, _ := st.Get(ctx, domain.Ref{Kind: "schedule", ID: "sched-daily"})
	if rec.StringProp("nextRunAt") != wantSameDay.Format(time.RFC3339) {
		t.Fatalf("bootstrap nextRunAt = %q, want %q", rec.StringProp("nextRunAt"), wantSameDay.Format(time.RFC3339))
	}

	// At 04:00 it fires once and schedules tomorrow at 04:00.
	eng.TickOnce(ctx, wantSameDay)
	if fired != 1 {
		t.Fatalf("expected 1 fire at 04:00, got %d", fired)
	}
	rec, _ = st.Get(ctx, domain.Ref{Kind: "schedule", ID: "sched-daily"})
	if rec.StringProp("nextRunAt") != wantNextDay.Format(time.RFC3339) {
		t.Fatalf("post-fire nextRunAt = %q, want %q", rec.StringProp("nextRunAt"), wantNextDay.Format(time.RFC3339))
	}
}

func TestAChangedTimeMovesTheNextRun(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.Local).UTC() }
	setting, sched := domain.Ref{Kind: "setting", ID: "nightly.time"}, domain.Ref{Kind: "schedule", ID: "nightly"}
	_, _ = st.Create(ctx, "setting", setting.ID, map[string]any{"value": "04:00"})
	_, _ = st.Create(ctx, "schedule", sched.ID, map[string]any{
		"enabled": true, "action": "x", "atTime": "04:00", "atTimeSetting": setting.ID, "atTimeSynced": "04:00",
	})
	fired, during := 0, func() {}
	eng := NewEngine(st, func(context.Context, string, map[string]any) (any, error) { fired++; during(); return nil, nil })
	check := func(what, wantAt string, wantNext time.Time, wantFired int) {
		t.Helper()
		sc, _ := st.Get(ctx, sched)
		set, _ := st.Get(ctx, setting)
		if sc.StringProp("atTime") != wantAt || set.StringProp("value") != wantAt || sc.StringProp("nextRunAt") != wantNext.Format(time.RFC3339) || fired != wantFired {
			t.Fatalf("%s: atTime %s, setting %s, next %s, fired %d; want %s, %s, %d", what, sc.StringProp("atTime"), set.StringProp("value"), sc.StringProp("nextRunAt"), fired, wantAt, wantNext.Format(time.RFC3339), wantFired)
		}
	}
	eng.TickOnce(ctx, at(28, 1))
	check("at first", "04:00", at(28, 4), 0)

	_, _ = st.SetProperty(ctx, setting, "value", "06:00")
	eng.TickOnce(ctx, at(28, 2))
	check("setting changed", "06:00", at(28, 6), 0)

	_, _ = st.SetProperty(ctx, sched, "atTime", "05:00")
	eng.TickOnce(ctx, at(28, 3))
	check("schedule changed", "05:00", at(28, 5), 0)

	during = func() { _, _ = st.Patch(ctx, sched, map[string]any{"atTime": "07:00"}) }
	eng.TickOnce(ctx, at(28, 5))
	during = func() {}
	eng.TickOnce(ctx, at(28, 5).Add(time.Second))
	check("changed while it ran", "07:00", at(28, 7), 1)
}
