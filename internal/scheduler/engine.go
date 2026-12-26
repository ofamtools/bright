package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// ActionInvoker executes any catalog action (spawn agent, run prompt, run pipeline, etc.).
type ActionInvoker func(ctx context.Context, actionID string, args map[string]any) (any, error)

// Engine runs customizable recurring schedules, agent loops, reminders, and first-class
// Pomodoro timers completely off the UI thread. Strictly encapsulated: zero exported fields.
type Engine struct {
	mu       sync.Mutex
	store    *store.Store
	invoker  ActionInvoker
	onTick   func()
	stopCh   chan struct{}
	stopOnce sync.Once
	started  bool
	ended    chan struct{} // closed after the last tick
}

// NewEngine creates a strictly encapsulated Scheduler & Pomodoro Engine.
func NewEngine(st *store.Store, invoker ActionInvoker) *Engine {
	return &Engine{
		store:   st,
		invoker: invoker,
		stopCh:  make(chan struct{}),
		ended:   make(chan struct{}),
	}
}

// SetInvoker sets or updates the catalog action invoker.
func (e *Engine) SetInvoker(fn ActionInvoker) {
	e.mu.Lock()
	e.invoker = fn
	e.mu.Unlock()
}

// SetTickCallback registers a non-blocking callback fired when timers update.
func (e *Engine) SetTickCallback(fn func()) {
	e.mu.Lock()
	e.onTick = fn
	e.mu.Unlock()
}

// Start launches the 1-second background ticker loop. Safe to call once.
func (e *Engine) Start() {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return
	}
	e.started = true
	e.mu.Unlock()
	go e.loop()
}

// Stop shuts down the background ticker cleanly.
func (e *Engine) Stop() {
	e.stopOnce.Do(func() {
		close(e.stopCh)
	})
}

// StopWithin also waits for a tick that is under way, because it writes to the store. It
// returns false if the tick takes longer, as it can when it runs a command.
func (e *Engine) StopWithin(limit time.Duration) bool {
	e.Stop()
	e.mu.Lock()
	started := e.started
	e.mu.Unlock()
	if !started {
		return true
	}
	select {
	case <-e.ended:
		return true
	case <-time.After(limit):
		return false
	}
}

func (e *Engine) loop() {
	defer close(e.ended)
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case now := <-ticker.C:
			e.TickOnce(context.Background(), now.UTC())
		}
	}
}

// TickOnce advances active Pomodoros by 1 second and fires any due recurring schedules/loops.
// Exported for deterministic unit testing without wall-clock sleeps.
func (e *Engine) TickOnce(ctx context.Context, now time.Time) {
	if e.store == nil {
		return
	}
	changed := false

	// 1. Advance running Pomodoro timers
	pomos, err := e.store.List(ctx, domain.Query{Kind: "pomodoro"})
	if err == nil {
		for _, p := range pomos {
			st := p.StringProp("state")
			if st != "focus" && st != "break" {
				continue
			}
			rem := p.IntProp("remainingSec")
			if rem > 1 {
				_, _ = e.store.SetProperty(ctx, p.Ref(), "remainingSec", rem-1)
				changed = true
				continue
			}
			// Timer completed a phase -> transition focus <-> break!
			nextState := "break"
			nextMins := p.IntProp("breakMinutes")
			if nextMins <= 0 {
				nextMins = 5
			}
			cycles := p.IntProp("cyclesCompleted")
			if st == "focus" {
				cycles++
			} else {
				nextState = "focus"
				nextMins = p.IntProp("focusMinutes")
				if nextMins <= 0 {
					nextMins = 25
				}
			}
			_, _ = e.store.Patch(ctx, p.Ref(), map[string]any{
				"state":           nextState,
				"remainingSec":    nextMins * 60,
				"cyclesCompleted": cycles,
			})
			if act := p.StringProp("onCompleteAction"); act != "" {
				e.invoke(ctx, act, map[string]any{
					"title":  fmt.Sprintf("Pomodoro %s finished -> %s", p.Title(), nextState),
					"taskId": p.StringProp("taskId"),
				})
			}
			changed = true
		}
	}

	// 2. Fire due recurring schedules, loops, and reminders
	scheds, err := e.store.List(ctx, domain.Query{Kind: "schedule"})
	if err == nil {
		for _, sc := range scheds {
			if !sc.BoolProp("enabled") {
				continue
			}
			maxRuns := sc.IntProp("maxRuns")
			runCount := sc.IntProp("runCount")
			if maxRuns > 0 && runCount >= maxRuns {
				_, _ = e.store.SetProperty(ctx, sc.Ref(), "enabled", false)
				changed = true
				continue
			}
			due := false
			nextStr := sc.StringProp("nextRunAt")
			if nextStr == "" {
				due = true
			} else if t, err := time.Parse(time.RFC3339, nextStr); err == nil && !now.Before(t) {
				due = true
			}
			if !due {
				continue
			}
			e.FireSchedule(ctx, sc, now)
			changed = true
		}
	}

	if changed {
		e.mu.Lock()
		cb := e.onTick
		e.mu.Unlock()
		if cb != nil {
			cb()
		}
	}
}

// FireSchedule executes one schedule/loop record immediately and schedules its nextRunAt.
func (e *Engine) FireSchedule(ctx context.Context, sc domain.Record, now time.Time) (string, error) {
	action := strings.TrimSpace(sc.StringProp("action"))
	if action == "" {
		if sc.StringProp("prompt") != "" {
			action = "pane.spawn"
		} else {
			action = "turn.create"
		}
	}
	args := map[string]any{}
	if raw, ok := sc.Props["args"]; ok && raw != nil {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &args)
	}
	if p := sc.StringProp("prompt"); p != "" {
		if _, has := args["prompt"]; !has {
			args["prompt"] = p
		}
		if _, has := args["text"]; !has {
			args["text"] = p
		}
	}
	if h := sc.StringProp("harness"); h != "" {
		if _, has := args["harness"]; !has {
			args["harness"] = h
		}
	}
	if tid := sc.StringProp("taskId"); tid != "" {
		if _, has := args["taskId"]; !has {
			args["taskId"] = tid
		}
	}
	if pid := sc.StringProp("paneId"); pid != "" {
		if _, has := args["id"]; !has {
			args["id"] = pid
		}
	}

	_, execErr := e.invoke(domain.WithOrigin(ctx, "Schedule: "+sc.Title()), action, args)

	intervalSec := sc.IntProp("everySeconds")
	if intervalSec <= 0 {
		intervalSec = 300
	}
	runCount := sc.IntProp("runCount") + 1
	maxRuns := sc.IntProp("maxRuns")
	enabled := sc.BoolProp("enabled")
	if maxRuns > 0 && runCount >= maxRuns {
		enabled = false
	}
	lastStatus := "ok"
	if execErr != nil {
		lastStatus = "error: " + execErr.Error()
	}
	_, _ = e.store.Patch(ctx, sc.Ref(), map[string]any{
		"runCount":   runCount,
		"enabled":    enabled,
		"lastRunAt":  now.UTC().Format(time.RFC3339),
		"nextRunAt":  now.UTC().Add(time.Duration(intervalSec) * time.Second).Format(time.RFC3339),
		"lastStatus": lastStatus,
	})
	return lastStatus, execErr
}

func (e *Engine) invoke(ctx context.Context, actionID string, args map[string]any) (any, error) {
	e.mu.Lock()
	inv := e.invoker
	e.mu.Unlock()
	if inv == nil {
		return nil, fmt.Errorf("no action invoker configured")
	}
	return inv(domain.WithOrigin(ctx, "Schedule"), actionID, args)
}
