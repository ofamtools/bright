package app

import (
	"cmp"
	"context"
	"sync"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/confirm"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/sysmon"
)

const (
	pageSystem pageID = "system"

	systemReadLimit = 20 * time.Second
	systemSizeLimit = 10 * time.Minute
	// systemAfterError is how long measuring rests when it did not work.
	systemAfterError = time.Minute
	// systemSettle is the time to look at a question before a key can say yes to it.
	systemSettle = time.Second
)

// systemHost runs what the System page needs away from the keys: measuring, making a plan and
// carrying it out. What comes out of those waits here for the next frame.
type systemHost struct {
	views backgroundRead[page.ShowSystem]

	mu     sync.Mutex
	every  time.Duration
	next   time.Time
	sizing bool
	ready  []func(*App)   // for the next frame
	asks   []systemAsking // questions, for a moment without another one
	settle time.Duration  // before a yes counts
	sizeAt time.Time      // no measuring of sizes before this
}

// systemAsking is a question that waits. It belongs to the page where somebody asked for it.
type systemAsking struct {
	page pageID
	left bool // the owner went somewhere else since
	open func(*App)
	drop func(*App)
}

func (h *systemHost) later(run func(*App)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ready = append(h.ready, run)
}

func (h *systemHost) askLater(ask systemAsking) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asks = append(h.asks, ask)
}

// take gives what has to run in this frame: every result, and one question when none is open.
// A question for a page that the owner left is dropped, and does not open under other keys.
func (h *systemHost) take(free bool, here pageID) []func(*App) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.ready
	h.ready = nil
	var wait []systemAsking
	for _, ask := range h.asks {
		switch {
		case ask.left || ask.page != here:
			out = append(out, ask.drop)
		case free:
			out, free = append(out, ask.open), false
		default:
			wait = append(wait, ask)
		}
	}
	h.asks = wait
	return out
}

// nowOn notes which questions lost their page. Not every page draws through feedSystem.
func (h *systemHost) nowOn(here pageID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.asks {
		h.asks[i].left = h.asks[i].left || h.asks[i].page != here
	}
}

// interval keeps how often to measure, and reports whether that is new.
func (h *systemHost) interval(every time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := h.every != 0 && h.every != every
	h.every = every
	return changed
}

func (h *systemHost) due(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !now.Before(h.next)
}

// found is what the last reading showed, once.
func (h *systemHost) found() (page.ShowSystem, bool) { return h.views.take() }

func (h *systemHost) startReading(now time.Time) bool {
	return h.due(now) && h.views.begin(0, true, now)
}

func (h *systemHost) read(show page.ShowSystem) { h.views.finish(show) }

func (h *systemHost) readAt(at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next = at
}

func (h *systemHost) settleTime() time.Duration { return cmp.Or(h.settle, systemSettle) }

func (h *systemHost) startSizing() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sizing || time.Now().Before(h.sizeAt) {
		return false
	}
	h.sizing = true
	return true
}

func (h *systemHost) sized(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sizing, h.next = false, time.Time{}
	if err != nil {
		h.sizeAt = time.Now().Add(systemAfterError)
	}
}

func (a *App) systemInterval() time.Duration {
	return time.Duration(max(1, min(3600, a.settingInt(domain.SystemSecondsSetting, 3)))) * time.Second
}

// systemInNavigation is false when the setting takes the page out of the page picker, the pins
// and the meters.
func (a *App) systemInNavigation() bool { return a.settingBool(domain.SystemPageSetting, true) }

func (a *App) systemPickerItems() []picker.Item {
	if !a.systemInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageSystem), Label: "▤ System (What Uses the Processor, Memory and Disk)", Badge: "page",
		Detail: "What uses the computer, what it belongs to, and what is safe to stop or free", Color: "sky",
	}}
}

// partOfMeter is the part of the page that a meter at the bottom leads to.
func partOfMeter(i int) string {
	return []string{domain.PartCPU, domain.PartMemory, domain.PartDisk}[max(0, min(2, i))]
}

func (a *App) openSystem(part string) dispatch.Result {
	a.switchPage(pageSystem)
	if part != "" {
		a.tell(pageSystem, page.ShowSystemPart{Part: part})
	}
	return dispatch.Result{Message: "Page -> System"}
}

func (a *App) systemAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
	case "system.ask":
		ask, _ := args["ask"].(domain.SystemAsk)
		a.planSystem(ask, domain.FormatValue(args["question"]))
		return dispatch.Result{}, true, nil
	case "ui.system.measure":
		a.system.readAt(time.Time{})
		a.measureSystemSizes(true)
		return dispatch.Result{Message: "Measuring again"}, true, nil
	}
	return a.openSystem(""), true, nil
}

// systemDue reports whether the page has to be drawn to measure again.
func (a *App) systemDue(now time.Time) bool {
	a.system.nowOn(a.ui.currentPage())
	return a.ui.onPage(pageSystem) && a.system.due(now)
}

// feedSystem runs before each frame. It shows what the background work found, and measures again
// while the page is open.
func (a *App) feedSystem(now time.Time) {
	for _, run := range a.system.take(!a.ui.hasOverlay() && a.inputMode() == "normal", a.ui.currentPage()) {
		run(a)
	}
	open := a.ui.onPage(pageSystem)
	if a.system.interval(a.systemInterval()) || !open && !a.settingBool("ui.sys_stats", true) {
		a.dropSysStats() // the next one starts when a meter or the page asks for it
	}
	if !open || a.store == nil {
		return
	}
	if read, ok := a.system.found(); ok {
		if snap, known := a.sysStatsSnapshot(); known {
			warn, high := sysStatsThresholds(a.settingInt("ui.sys_stats_warn_pct", defaultSysStatsWarnPct), a.settingInt("ui.sys_stats_error_pct", defaultSysStatsErrorPct))
			read.View.Meters = sysmon.Meters(snap, warn, high)
		}
		a.tell(pageSystem, read)
	}
	if !a.system.startReading(now) {
		return
	}
	a.sysStatsSnapshot() // starts the meters, also when the ones at the bottom are off
	every := a.systemInterval()
	a.system.readAt(now.Add(every))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), systemReadLimit)
		defer cancel()
		view, err := a.dispatcher.SystemView(ctx)
		if err != nil {
			a.system.readAt(time.Now().Add(max(every, systemAfterError)))
		}
		a.system.read(page.ShowSystem{View: view, Err: err})
		a.markDirty()
		if a.dispatcher.SystemSizesDue(ctx) {
			a.measureSystemSizes(false)
		}
	}()
}

// measureSystemSizes takes as long as the tools need, so it never runs twice at once.
func (a *App) measureSystemSizes(force bool) {
	if !a.system.startSizing() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), systemSizeLimit)
		defer cancel()
		err := a.dispatcher.MeasureSystem(ctx, force)
		a.system.sized(err)
		if err != nil {
			a.system.later(func(a *App) { a.setStatus("The disk could not be measured: "+err.Error(), true) })
		}
		a.markDirty()
	}()
}

// planSystem looks at one thing again, and then opens the question about it. The question comes
// every time: no setting takes it away.
func (a *App) planSystem(ask domain.SystemAsk, question string) {
	a.setStatus("Looking at it…", false)
	from := a.ui.currentPage()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), systemSizeLimit)
		defer cancel()
		plan, err := a.dispatcher.PlanSystem(ctx, ask)
		if err != nil {
			a.system.later(func(a *App) { a.systemResult(err.Error(), true, question) })
		} else {
			a.system.askLater(systemAsking{page: from, open: func(a *App) { a.askSystem(plan, question) }, drop: func(a *App) {
				a.systemResult("Nothing was done with "+plan.Row.Name+": you left the page before the question came", false, question)
			}})
		}
		a.markDirty()
	}()
}

// tellConfirm has the open question notice each key, also those that mean nothing to it.
func (a *App) tellConfirm(key string) {
	if p, ok := a.hosted.modal(a.ui.currentOverlay()); ok {
		if d, ok := p.(*confirm.Dialog); ok {
			if !d.Placed() { // the key came before the first frame
				w, h := a.screen.Size()
				box := a.confirmBox(render.Rect{Y: 1, W: w, H: max(4, h-2)}, d)
				a.do(p, page.Settle{W: box.W, H: box.H})
			}
			d.Pressed(key, time.Now())
		}
	}
}

// systemAway runs an action that has to look at the computer first, away from the keys. What an
// agent started with app.send stays the agent's: it is not the owner's key any more out there.
func (a *App) systemAway(actionID string, args map[string]any) bool {
	agents := !a.queue.byUser()
	switch actionID {
	case "system.list", "system.status", "system.history_steps":
	case "system.stop", "system.free", "system.trim", "system.allow", "system.revoke":
		if !agents { // it only opens the question, and that looks in the background
			return false
		}
	default:
		return false
	}
	ctx := context.Background()
	if agents {
		ctx = domain.WithOrigin(ctx, "app.send")
	}
	a.setStatus("Looking at it…", false)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, systemSizeLimit)
		defer cancel()
		res, err := a.dispatcher.Execute(ctx, actionID, args)
		a.system.later(func(a *App) {
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.setStatus(res.Message, false)
		})
		a.markDirty()
	}()
	return true
}

func (a *App) askSystem(plan domain.SystemPlan, question string) {
	size := domain.SystemSize(plan.Bytes)
	words := map[string][2]string{
		domain.SystemStop: {"Stop ", "Stop It"}, domain.SystemKill: {"End by force: ", "End by Force"},
		domain.SystemAllow: {"Let it run these commands: ", "Allow"}, domain.SystemRevoke: {"Take back your yes to ", "Take It Back"},
		domain.SystemFree: {"Free ", "Free " + size}, domain.SystemTrim: {"Trim ", "Trim " + size},
	}[plan.Ask.Verb]
	a.setStatus("", false)
	a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{
		Title: cmp.Or(plan.Title, words[0]+plan.Row.Name+"?"), Badge: plan.Row.Safety, Body: plan.Text, TargetIcon: "▤", TargetLabel: plan.Row.Name, TargetMeta: plan.Head, ConfirmLabel: words[1], CancelLabel: "Cancel",
		Settle: a.system.settleTime(), ByChoice: plan.Ask.Verb == domain.SystemKill,
		HardDanger: plan.Ask.Verb == domain.SystemKill || plan.Row.Safety != domain.SystemSafe,
	}), func(answer any) {
		if _, yes := answer.(confirm.Accepted); !yes {
			a.systemResult("Nothing was done", false, question)
			return
		}
		if !a.queue.byUser() { // keys that an agent sent
			a.systemResult("Nothing was done: only you can say yes to this", true, question)
			return
		}
		a.doSystem(plan, question)
	})
}

func (a *App) doSystem(plan domain.SystemPlan, question string) {
	a.setStatus(map[string]string{
		domain.SystemStop: "Asked it to end…", domain.SystemKill: "Ending it…", domain.SystemFree: "Freeing it…", domain.SystemTrim: "Trimming it…", domain.SystemAllow: "", domain.SystemRevoke: "",
	}[plan.Ask.Verb], false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), systemSizeLimit)
		defer cancel()
		done, err := a.dispatcher.DoSystem(ctx, plan)
		a.system.readAt(time.Time{})
		a.system.later(func(a *App) {
			switch {
			case err != nil:
				a.systemResult(err.Error(), true, question)
			case done.Again != nil && a.ui.onPage(pageSystem):
				a.setStatus(done.Text, true)
				a.planSystem(*done.Again, question)
			case done.Again != nil:
				a.systemResult(done.Text+". On the System page, x on it asks to end it by force", true, question)
			default:
				a.systemResult(done.Text, done.Failed, question)
			}
		})
		a.markDirty()
	}()
}

// systemResult says what came of it, also to the agent that asked for it.
func (a *App) systemResult(text string, failed bool, question string) {
	a.setStatus(text, failed)
	if err := a.dispatcher.SystemAnswered(a.ctxBG(), question, text); err != nil {
		a.setStatus(text+" (the agent could not be told: "+err.Error()+")", true)
	}
}
