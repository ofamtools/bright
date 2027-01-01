package scheduler

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestSchedulerRecurringLoopAndPomodoro(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	called := 0
	eng := NewEngine(st, func(_ context.Context, actionID string, _ map[string]any) (any, error) {
		if actionID == "turn.create" {
			called++
		}
		return actionID, nil
	})

	// 1. Recurring schedule fires when due and stops after maxRuns
	_, _ = st.Create(ctx, "schedule", "sched-1", map[string]any{
		"title":        "Check PR status",
		"enabled":      true,
		"everySeconds": 60,
		"maxRuns":      2,
		"action":       "turn.create",
		"prompt":       "Check open PRs",
	})
	now := time.Now().UTC()
	eng.TickOnce(ctx, now)
	if called != 1 {
		t.Fatalf("expected 1 schedule fire, got %d", called)
	}
	// Not due yet at +30s
	eng.TickOnce(ctx, now.Add(30*time.Second))
	if called != 1 {
		t.Fatalf("should not fire early, got %d", called)
	}
	// Due at +61s -> hits maxRuns=2 and disables itself
	eng.TickOnce(ctx, now.Add(61*time.Second))
	if called != 2 {
		t.Fatalf("expected 2 fires, got %d", called)
	}
	rec, _ := st.Get(ctx, domain.Ref{Kind: "schedule", ID: "sched-1"})
	if rec.BoolProp("enabled") {
		t.Fatalf("expected schedule disabled after reaching maxRuns")
	}

	// 2. Pomodoro ticks down and transitions focus -> break
	_, _ = st.Create(ctx, "pomodoro", "pomo-1", map[string]any{
		"title":        "Deep Work",
		"state":        "focus",
		"focusMinutes": 25,
		"breakMinutes": 5,
		"remainingSec": 2,
	})
	eng.TickOnce(ctx, now.Add(62*time.Second))
	p1, _ := st.Get(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-1"})
	if p1.IntProp("remainingSec") != 1 {
		t.Fatalf("want remainingSec=1, got %d", p1.IntProp("remainingSec"))
	}
	eng.TickOnce(ctx, now.Add(63*time.Second))
	p2, _ := st.Get(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-1"})
	if p2.StringProp("state") != "break" || p2.IntProp("cyclesCompleted") != 1 {
		t.Fatalf("expected transition to break with cycles=1, got %+v", p2.Props)
	}
}

func TestSchedulerAndPomodoroForwardChecklistID(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	var got []map[string]any
	eng := NewEngine(st, func(_ context.Context, _ string, args map[string]any) (any, error) {
		got = append(got, args)
		return nil, nil
	})
	_, _ = st.Create(ctx, "schedule", "sched-cl", map[string]any{
		"title":        "Checklist loop",
		"enabled":      true,
		"everySeconds": 60,
		"action":       "pane.spawn",
		"prompt":       "Work through checklist",
		"checklistId":  "chec-123",
	})
	_, _ = st.Create(ctx, "pomodoro", "pomo-cl", map[string]any{
		"title":            "Checklist Focus",
		"state":            "focus",
		"focusMinutes":     25,
		"breakMinutes":     5,
		"remainingSec":     1,
		"checklistId":      "chec-123",
		"onCompleteAction": "turn.create",
	})
	eng.TickOnce(ctx, time.Now().UTC())
	if len(got) != 2 {
		t.Fatalf("expected 2 invocations (pomodoro + schedule), got %d: %+v", len(got), got)
	}
	for i, args := range got {
		if args["checklistId"] != "chec-123" {
			t.Fatalf("invocation %d missing checklistId=chec-123: %+v", i, args)
		}
	}
}
