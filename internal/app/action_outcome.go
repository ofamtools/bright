package app

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// slowActionLimit ends an action that waits for another machine. Most have a shorter limit of their own.
const slowActionLimit = 30 * time.Second

// ranAction is an action that somebody started, with what it gave back.
type ranAction struct {
	ID   string
	Args map[string]any
	Res  dispatch.Result
	Err  error
	From pageID // the page that was open when it started
	Away bool   // it waits, and the owner was on another page than Result since
}

// runAway runs an action in the background. What an agent started with app.send stays the
// agent's: it is not the owner's key any more out there, and it does not move the window.
func (a *App) runAway(id string, args map[string]any, limit time.Duration) {
	ran, agents, ctx := ranAction{ID: id, Args: args, From: a.ui.currentPage()}, !a.queue.byUser(), context.Background()
	wc := a.currentWindowContext()
	if agents {
		ctx = domain.WithOrigin(ctx, "app.send")
	} else {
		ctx = store.ByUser(actionhistory.WithSurface(ctx, "tui"))
	}
	ctx = actionhistory.WithWindowContext(ctx, wc)
	var focused any
	if rec, ok := a.focusedRecord(); ok {
		focused = rec
	}
	ctx = dispatch.OffWindow(ctx, focused, func(run func()) { a.calls.hand(run, a.markDirty) })
	if actionhistory.ShouldRecord(id, a.ui.settingBool(actionhistory.IncludeNavigationSetting, false)) {
		a.recordedSeq++
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		_ = a.store.Flush(ctx) // what the owner did before comes first
		ran.Res, ran.Err = a.dispatcher.Execute(ctx, id, args)
		a.calls.leave(func() {
			if agents {
				a.ui.sayOutcome(ran)
			} else {
				a.finishedLate(ran)
			}
		}, a.markDirty)
	}()
}

func (u *uiState) sayOutcome(ran ranAction) {
	if ran.Err != nil {
		u.setStatus(ran.Err.Error(), true)
	} else {
		u.setStatus(ran.Res.Message, false)
	}
}

// finishedLate shows an outcome as if the action had just run, when the owner still waits for
// it. When he types or is on another page by then, an answer waits for him.
func (a *App) finishedLate(ran ranAction) {
	if a.ui.onPage(ran.From) && a.takesPage() {
		_ = a.finished(ran.ID, ran.Args, ran.Res, ran.Err)
		return
	}
	a.ui.sayOutcome(ran)
	if ran.Err != nil {
		return
	}
	if _, answered := ran.Res.Answer(); answered && a.ui.settingBool(domain.ActionResultsSetting, true) {
		ran.Away = false
		a.ui.keepAnswer(&ran)
		a.ui.setStatus(a.titleOf(ran.ID)+" has answered: "+a.wayToPage(pageResult)+" opens it", false)
	}
	a.warn(ran.ID, ran.Res)
}

func (a *App) titleOf(actionID string) string {
	if sp, ok := a.actionSpec(actionID); ok {
		return sp.Title
	}
	return actionID
}

// takesPage says that nothing is lost when another page opens now.
func (a *App) takesPage() bool { return !a.ui.hasOverlay() && a.inputMode() == "normal" }

// followKept opens what waits, an answer or warnings, when the owner comes to the Result page.
// One who was there all the time asks for it with the key.
func (a *App) followKept() {
	ran, warned := a.ui.keptAnswer(), a.ui.waitingWarnings()
	if !a.ui.onPage(pageResult) {
		if ran != nil {
			ran.Away = true
		}
		warned.leave()
	} else if (ran != nil && ran.Away || warned.follow()) && a.takesPage() {
		a.openKept()
	}
}

func (a *App) openKept() {
	if ran := a.ui.keptAnswer(); ran != nil {
		a.ui.keepAnswer(nil)
		a.showAnswer(ran.ID, ran.Args, ran.Res)
	}
	a.openWarnings()
}

func (u *uiState) keepAnswer(ran *ranAction) { u.kept = ran }
func (u *uiState) keptAnswer() *ranAction    { return u.kept }
