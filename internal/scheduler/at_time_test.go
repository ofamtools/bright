package scheduler

import (
	"context"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

func TestNextDailyAtAndWallClockBootstrap(t *testing.T) {
	loc := time.Local
	before := time.Date(2026, 12, 28, 3, 30, 0, 0, loc)
	next, ok := NextDailyAt("04:00", before)
	if !ok {
		t.Fatalf("expected valid 04:00")
	}
	wantSameDay := time.Date(2026, 12, 28, 4, 0, 0, 0, loc).UTC()
	if !next.Equal(wantSameDay) {
		t.Fatalf("NextDailyAt before 04:00 = %s, want %s", next, wantSameDay)
	}

	after := time.Date(2026, 12, 28, 4, 0, 0, 0, loc)
	next2, ok := NextDailyAt("04:00", after)
	if !ok {
		t.Fatalf("expected valid 04:00 after firing")
	}
	wantNextDay := time.Date(2026, 12, 29, 4, 0, 0, 0, loc).UTC()
	if !next2.Equal(wantNextDay) {
		t.Fatalf("NextDailyAt at 04:00 = %s, want %s", next2, wantNextDay)
	}

	if _, ok := NextDailyAt("25:99", before); ok {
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
