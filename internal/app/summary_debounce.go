package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
)

const (
	defaultSummaryDebounce      = 30 * time.Second
	defaultScopeRefreshDebounce = 5 * time.Second
	defaultScopeRefreshCooldown = 60 * time.Second
)

type paneSummaryState struct {
	status          string
	statusChangedAt time.Time
	turnID          string
	generation      uint64
	timer           *time.Timer
}

type scopeRefreshState struct {
	timer   *time.Timer
	lastRun time.Time
	gen     uint64
}

// summaryDebouncer enforces write-once, status-stability-debounced turn summarization:
// auto-summarization only fires after a pane enters a turn-ended state (idle/exited)
// and its status remains unchanged for the full debounce interval (default 30s).
// It also schedules debounced, rate-limited scope refreshes (task/lane) and tracked async tasks.
// Strictly encapsulated: zero exported fields, zero struct embedding.
type summaryDebouncer struct {
	mu            sync.Mutex
	panes         map[string]*paneSummaryState
	inFlight      map[string]bool
	scopes        map[string]*scopeRefreshState
	scopeInFlight map[string]bool
	onFire        func(paneID, turnID string)
	delay         time.Duration // optional test override; 0 uses caller's debounce duration
	scopeDelay    time.Duration // optional test override for task/lane cascade debounce
	scopeCooldown time.Duration // optional test override for task/lane cascade cooldown
	stopped       bool
	runCtx        context.Context
	runCancel     context.CancelFunc
	wg            sync.WaitGroup
}

func newSummaryDebouncer(onFire func(paneID, turnID string)) *summaryDebouncer {
	ctx, cancel := context.WithCancel(context.Background())
	return &summaryDebouncer{
		panes:         make(map[string]*paneSummaryState),
		inFlight:      make(map[string]bool),
		scopes:        make(map[string]*scopeRefreshState),
		scopeInFlight: make(map[string]bool),
		onFire:        onFire,
		runCtx:        ctx,
		runCancel:     cancel,
	}
}

func (d *summaryDebouncer) context() context.Context {
	d.mu.Lock()
	ctx := d.runCtx
	d.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (d *summaryDebouncer) setDelayOverride(dur time.Duration) {
	d.mu.Lock()
	d.delay = dur
	d.mu.Unlock()
}

func (d *summaryDebouncer) setScopeTimingOverride(delay, cooldown time.Duration) {
	d.mu.Lock()
	d.scopeDelay = delay
	d.scopeCooldown = cooldown
	d.mu.Unlock()
}

func (d *summaryDebouncer) stop() {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	d.stopped = true
	for _, st := range d.panes {
		if st.timer != nil {
			st.timer.Stop()
			st.timer = nil
		}
	}
	for _, st := range d.scopes {
		if st.timer != nil {
			st.timer.Stop()
			st.timer = nil
		}
	}
	cancel := d.runCancel
	d.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	d.wg.Wait()
}

func scopeRefreshKey(scope, targetID string) string {
	return scope + "\x00" + targetID
}

// scheduleScope debounces and rate-limits non-blocking refreshes for higher-level scopes
// (task, lane) so turn bursts coalesce without hammering CPU or spawning runaway agents.
func (d *summaryDebouncer) scheduleScope(scope, targetID string, debounce, cooldown time.Duration, fn func(scope, targetID string)) {
	if scope == "" || targetID == "" || fn == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	if d.scopeDelay > 0 {
		debounce = d.scopeDelay
	}
	if d.scopeCooldown > 0 {
		cooldown = d.scopeCooldown
	}
	if debounce <= 0 {
		debounce = defaultScopeRefreshDebounce
	}
	if cooldown <= 0 {
		cooldown = defaultScopeRefreshCooldown
	}
	key := scopeRefreshKey(scope, targetID)
	if d.scopeInFlight[key] {
		return
	}
	st, ok := d.scopes[key]
	if !ok {
		st = &scopeRefreshState{}
		d.scopes[key] = st
	}
	if st.timer != nil {
		// Already scheduled; coalesce burst into the pending timer.
		return
	}
	wait := debounce
	if !st.lastRun.IsZero() {
		if elapsed := time.Since(st.lastRun); elapsed < cooldown {
			if rem := cooldown - elapsed; rem > wait {
				wait = rem
			}
		}
	}
	st.gen++
	gen := st.gen
	sc, tid := scope, targetID
	st.timer = time.AfterFunc(wait, func() {
		d.fireScope(sc, tid, gen, fn)
	})
}

func (d *summaryDebouncer) fireScope(scope, targetID string, gen uint64, fn func(scope, targetID string)) {
	key := scopeRefreshKey(scope, targetID)
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	st, ok := d.scopes[key]
	if !ok || st.gen != gen || d.scopeInFlight[key] {
		d.mu.Unlock()
		return
	}
	st.timer = nil
	d.scopeInFlight[key] = true
	d.wg.Add(1)
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		if cur, exists := d.scopes[key]; exists {
			cur.lastRun = time.Now()
		}
		delete(d.scopeInFlight, key)
		d.mu.Unlock()
		d.wg.Done()
	}()

	fn(scope, targetID)
}

// runAsync runs a short non-blocking background callback tracked by stop() and runCtx.
func (d *summaryDebouncer) runAsync(fn func(context.Context)) {
	if fn == nil {
		return
	}
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	ctx := d.runCtx
	d.wg.Add(1)
	d.mu.Unlock()

	go func() {
		defer d.wg.Done()
		if ctx == nil {
			ctx = context.Background()
		}
		if ctx.Err() != nil {
			return
		}
		fn(ctx)
	}()
}

func isTurnOverPaneStatus(status string) bool {
	s := strings.ToLower(strings.TrimSpace(status))
	return s == "idle" || s == "exited"
}

func summaryFlightKey(paneID, turnID string) string {
	return paneID + "\x00" + turnID
}

// observe records a pane's latest status and turn. Any change in pane status cancels
// and restarts the stability window; repeated observations with the same status keep
// the existing countdown intact. Once a turn already has a summary, nothing is scheduled.
func (d *summaryDebouncer) observe(paneID, status, turnID string, hasSummary bool, debounce time.Duration) {
	if paneID == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return
	}
	if d.delay > 0 {
		debounce = d.delay
	}
	st, ok := d.panes[paneID]
	if !ok {
		st = &paneSummaryState{status: status, statusChangedAt: time.Now(), turnID: turnID}
		d.panes[paneID] = st
	} else {
		statusChanged := st.status != status
		turnChanged := turnID != "" && st.turnID != turnID
		if statusChanged {
			if st.timer != nil {
				st.timer.Stop()
				st.timer = nil
			}
			st.status = status
			st.statusChangedAt = time.Now()
			st.generation++
		}
		if turnChanged {
			if st.timer != nil {
				st.timer.Stop()
				st.timer = nil
			}
			st.turnID = turnID
			st.generation++
		}
	}

	if !isTurnOverPaneStatus(status) || turnID == "" || hasSummary {
		if st.timer != nil {
			st.timer.Stop()
			st.timer = nil
		}
		return
	}
	if d.inFlight[summaryFlightKey(paneID, turnID)] {
		return
	}
	if st.timer != nil {
		// Status has not changed since this countdown began; let the existing timer complete.
		return
	}
	if debounce <= 0 {
		debounce = defaultSummaryDebounce
	}
	gen := st.generation
	pid := paneID
	tid := turnID
	st.timer = time.AfterFunc(debounce, func() {
		d.fire(pid, tid, gen)
	})
}

func (d *summaryDebouncer) fire(paneID, turnID string, gen uint64) {
	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		return
	}
	st, ok := d.panes[paneID]
	if !ok || st.generation != gen || st.turnID != turnID || !isTurnOverPaneStatus(st.status) {
		d.mu.Unlock()
		return
	}
	key := summaryFlightKey(paneID, turnID)
	if d.inFlight[key] {
		st.timer = nil
		d.mu.Unlock()
		return
	}
	st.timer = nil
	d.inFlight[key] = true
	d.wg.Add(1)
	cb := d.onFire
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.inFlight, key)
		d.mu.Unlock()
		d.wg.Done()
	}()

	if cb != nil {
		cb(paneID, turnID)
	}
}

func (a *App) summarizerContext() context.Context {
	if a.summarizer != nil {
		return a.summarizer.context()
	}
	return context.Background()
}

func (a *App) summaryDebounceDuration() time.Duration {
	ctx := context.Background()
	if rec, err := a.store.Get(ctx, domain.Ref{Kind: "setting", ID: "feed.summary_debounce_sec"}); err == nil {
		if v, ok := rec.Prop("value"); ok && v != nil {
			if sec := formFieldInt(v); sec > 0 {
				return time.Duration(sec) * time.Second
			}
		}
	}
	return defaultSummaryDebounce
}

func (a *App) summaryMode() string {
	if a.store == nil {
		return domain.SummaryModeHeuristic
	}
	return dispatch.LoadSummaryConfig(a.summarizerContext(), a.store).Mode
}

// writeAutoTurnSummary writes a turn's summary strictly ONCE when its pane's turn has
// finished and the pane's status has remained stable for the debounce interval.
// Respects summary.mode ("agent", "heuristic", or "off") and cancels cleanly on stop().
func (a *App) writeAutoTurnSummary(paneID, turnID string) {
	if a.store == nil || turnID == "" {
		return
	}
	ctx := a.summarizerContext()
	if ctx.Err() != nil {
		return
	}
	cfg := dispatch.LoadSummaryConfig(ctx, a.store)
	if cfg.Mode == domain.SummaryModeOff || !cfg.AutoSummarize {
		return
	}
	tr, err := a.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return
	}
	// Write-once invariant: never overwrite an existing summary automatically.
	if strings.TrimSpace(tr.StringProp("summary")) != "" {
		return
	}
	var tail []string
	if strings.TrimSpace(tr.StringProp("response")) == "" && paneID != "" && a.mux != nil {
		tail, _ = a.mux.RecentLines(paneID, 8)
	}
	res, err := dispatch.SummarizeTurn(ctx, a.store, tr.ID, tail)
	if err != nil || res.Skipped || ctx.Err() != nil {
		return
	}
	if paneID != "" {
		_, _, _ = dispatch.UpsertPaneSummaryReportHeuristic(ctx, a.store, paneID)
	}
	a.cascadeIncomingSummaryRefresh(ctx, paneID, tr)
	a.markDirty()
}
