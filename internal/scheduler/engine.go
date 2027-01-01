package scheduler

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/scheduler/dailyat"
	"ofam.dev/mabuchii/internal/store"
)

const (
	safetyInterval = 30 * time.Second
	pomoInterval   = 1 * time.Second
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
	wake     chan struct{}
	scans    atomic.Int64
}

// NewEngine creates a strictly encapsulated Scheduler & Pomodoro Engine.
func NewEngine(st *store.Store, invoker ActionInvoker) *Engine {
	return &Engine{store: st, invoker: invoker, stopCh: make(chan struct{}), ended: make(chan struct{}), wake: make(chan struct{}, 1)}
}

// SetInvoker sets or updates the catalog action invoker.
func (e *Engine) SetInvoker(fn ActionInvoker) { e.mu.Lock(); e.invoker = fn; e.mu.Unlock() }

// SetTickCallback registers a non-blocking callback fired when timers update.
func (e *Engine) SetTickCallback(fn func()) { e.mu.Lock(); e.onTick = fn; e.mu.Unlock() }

// Start launches the event-driven background scheduler loop. Safe to call once.
func (e *Engine) Start() {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return
	}
	e.started = true
	var unsub func()
	if e.store != nil {
		unsub = e.store.Subscribe(e.onStoreEvent)
	}
	e.mu.Unlock()
	go e.loop(unsub)
}

// Stop shuts down the background loop cleanly.
func (e *Engine) Stop() { e.stopOnce.Do(func() { close(e.stopCh) }) }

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

func (e *Engine) onStoreEvent(ev domain.Event) {
	if ev.Ref.Kind != "" && ev.Ref.Kind != "schedule" && ev.Ref.Kind != "pomodoro" {
		return
	}
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) scanCount() int64 { return e.scans.Load() }

func (e *Engine) loop(unsub func()) {
	defer close(e.ended)
	if unsub != nil {
		defer unsub()
	}
	var lastPomo time.Time
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		default:
		}
		select {
		case <-e.stopCh:
			return
		case <-timer.C:
		case <-e.wake:
		}
		now := time.Now().UTC()
		tickPomo := !lastPomo.IsZero() && now.Sub(lastPomo) >= pomoInterval
		e.scans.Add(1)
		delay, activePomo := e.step(context.Background(), now, tickPomo)
		switch {
		case !activePomo:
			lastPomo = time.Time{}
		case lastPomo.IsZero() || tickPomo:
			lastPomo = now
		}
		if activePomo {
			delay = min(delay, max(10*time.Millisecond, pomoInterval-time.Since(lastPomo)))
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(delay)
	}
}

// TickOnce advances active Pomodoros by 1 second and fires any due recurring schedules/loops.
// Exported for deterministic unit testing without wall-clock sleeps.
func (e *Engine) TickOnce(ctx context.Context, now time.Time) { e.step(ctx, now, true) }

func (e *Engine) step(ctx context.Context, now time.Time, tickPomo bool) (time.Duration, bool) {
	if e.store == nil {
		return safetyInterval, false
	}
	pomoChanged, activePomo := e.tickPomodoros(ctx, tickPomo)
	schedChanged, nextDelay := e.tickSchedules(ctx, now)
	if pomoChanged || schedChanged {
		e.mu.Lock()
		cb := e.onTick
		e.mu.Unlock()
		if cb != nil {
			cb()
		}
	}
	return nextDelay, activePomo
}

func (e *Engine) tickPomodoros(ctx context.Context, advance bool) (changed, active bool) {
	ctx = domain.WithBackgroundOrigin(ctx, "Schedule")
	pomos, err := e.store.List(ctx, domain.Query{Kind: "pomodoro"})
	if err != nil {
		return false, false
	}
	for _, p := range pomos {
		st := p.StringProp("state")
		if st != "focus" && st != "break" {
			continue
		}
		active = true
		if !advance {
			continue
		}
		if rem := p.IntProp("remainingSec"); rem > 1 {
			_, _ = e.store.SetProperty(ctx, p.Ref(), "remainingSec", rem-1)
			changed = true
			continue
		}
		nextState, nextMins := "break", max(0, p.IntProp("breakMinutes"))
		if nextMins == 0 {
			nextMins = 5
		}
		cycles := p.IntProp("cyclesCompleted")
		if st == "focus" {
			cycles++
		} else {
			if nextState, nextMins = "focus", max(0, p.IntProp("focusMinutes")); nextMins == 0 {
				nextMins = 25
			}
		}
		_, _ = e.store.Patch(ctx, p.Ref(), map[string]any{"state": nextState, "remainingSec": nextMins * 60, "cyclesCompleted": cycles})
		if act := p.StringProp("onCompleteAction"); act != "" {
			args := map[string]any{"title": fmt.Sprintf("Pomodoro %s finished -> %s", p.Title(), nextState), "taskId": p.StringProp("taskId")}
			if cid := strings.TrimSpace(p.StringProp("checklistId")); cid != "" {
				args["checklistId"] = cid
			}
			e.invoke(ctx, act, args)
		}
		changed = true
	}
	return changed, active
}

func (e *Engine) tickSchedules(ctx context.Context, now time.Time) (changed bool, nextDelay time.Duration) {
	ctx = domain.WithBackgroundOrigin(ctx, "Schedule")
	nextDelay = safetyInterval
	scheds, err := e.store.List(ctx, domain.Query{Kind: "schedule"})
	if err != nil {
		return false, nextDelay
	}
	for _, sc := range scheds {
		sc = dailyat.FollowSetting(ctx, e.store, sc, now)
		if !sc.BoolProp("enabled") {
			continue
		}
		maxRuns, runCount := sc.IntProp("maxRuns"), sc.IntProp("runCount")
		if maxRuns > 0 && runCount >= maxRuns {
			_, _ = e.store.SetProperty(ctx, sc.Ref(), "enabled", false)
			changed = true
			continue
		}
		due := false
		if nextStr := sc.StringProp("nextRunAt"); nextStr == "" {
			if next, ok := dailyat.Next(sc.StringProp("atTime"), now); ok {
				_, _ = e.store.SetProperty(ctx, sc.Ref(), "nextRunAt", next.Format(time.RFC3339))
				nextDelay = min(nextDelay, max(time.Millisecond, next.Sub(now)))
				changed = true
				continue
			}
			due = true
		} else if t, err := time.Parse(time.RFC3339, nextStr); err == nil {
			if next, ok := dailyat.Next(sc.StringProp("atTime"), now); ok && !dailyat.Is(sc.StringProp("atTime"), t) {
				_, _ = e.store.SetProperty(ctx, sc.Ref(), "nextRunAt", next.Format(time.RFC3339))
				nextDelay = min(nextDelay, max(time.Millisecond, next.Sub(now)))
				changed = true
			} else if !now.Before(t) {
				due = true
			} else {
				nextDelay = min(nextDelay, max(time.Millisecond, t.Sub(now)))
			}
		}
		if !due {
			continue
		}
		e.FireSchedule(ctx, sc, now)
		changed = true
		if maxRuns == 0 || runCount+1 < maxRuns {
			nextDelay = min(nextDelay, max(time.Millisecond, nextRunAt(sc, now).Sub(now)))
		}
	}
	return changed, nextDelay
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
	setDefault := func(key, val string) {
		if val != "" {
			if _, has := args[key]; !has {
				args[key] = val
			}
		}
	}
	setDefault("prompt", sc.StringProp("prompt"))
	setDefault("text", sc.StringProp("prompt"))
	setDefault("harness", sc.StringProp("harness"))
	setDefault("checklistId", sc.StringProp("checklistId"))
	setDefault("taskId", sc.StringProp("taskId"))
	setDefault("id", sc.StringProp("paneId"))

	schedCtx := domain.WithBackgroundOrigin(ctx, "Schedule: "+sc.Title())
	_, execErr := e.invoke(schedCtx, action, args)
	if fresh, err := e.store.Get(schedCtx, sc.Ref()); err == nil {
		sc = fresh // the action, or someone while it ran, can have changed the schedule
	}
	runCount, maxRuns := sc.IntProp("runCount")+1, sc.IntProp("maxRuns")
	enabled := sc.BoolProp("enabled") && (maxRuns <= 0 || runCount < maxRuns)
	lastStatus := "ok"
	if execErr != nil {
		lastStatus = "error: " + execErr.Error()
	}
	_, _ = e.store.Patch(schedCtx, sc.Ref(), map[string]any{
		"runCount":   runCount,
		"enabled":    enabled,
		"lastRunAt":  now.UTC().Format(time.RFC3339),
		"nextRunAt":  nextRunAt(sc, now).Format(time.RFC3339),
		"lastStatus": lastStatus,
	})
	return lastStatus, execErr
}

func nextRunAt(sc domain.Record, now time.Time) time.Time {
	if t, ok := dailyat.Next(sc.StringProp("atTime"), now); ok {
		return t
	}
	return now.UTC().Add(time.Duration(cmp.Or(max(0, sc.IntProp("everySeconds")), 300)) * time.Second)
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
