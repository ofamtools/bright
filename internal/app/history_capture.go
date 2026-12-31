package app

import (
	"cmp"
	"context"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func (a *App) beginRecordingAction() func() {
	a.recordingAction++
	return func() {
		if a.recordingAction > 0 {
			a.recordingAction--
		}
	}
}

func (a *App) currentPageToken() string {
	if a.ui == nil {
		return ""
	}
	cur := a.ui.currentPage()
	if cur == pageCustom || cur == pageExtension {
		if cid := strings.TrimSpace(a.activeCustomPageID()); cid != "" {
			return "page:" + cid
		}
	}
	return string(cur)
}

func (a *App) currentOrigin() string {
	if a.queue == nil || a.queue.byUser() {
		return domain.MutationOriginUser
	}
	return ""
}

func (a *App) currentWindowContext() actionhistory.WindowContext {
	wc := actionhistory.WindowContext{
		Page:   a.currentPageToken(),
		Origin: a.currentOrigin(),
	}
	if rec, ok := a.focusedRecord(); ok {
		wc.FocusedKind = rec.Kind
		wc.FocusedID = rec.ID
	}
	return wc
}

func (a *App) withWindowContext(ctx context.Context, sync bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	wc := a.currentWindowContext()
	if existing := actionhistory.WindowContextFrom(ctx); existing != (actionhistory.WindowContext{}) {
		wc.Page = cmp.Or(existing.Page, wc.Page)
		wc.FromPage = cmp.Or(existing.FromPage, wc.FromPage)
		wc.FocusedKind = cmp.Or(existing.FocusedKind, wc.FocusedKind)
		wc.FocusedID = cmp.Or(existing.FocusedID, wc.FocusedID)
		wc.Origin = cmp.Or(existing.Origin, wc.Origin)
	}
	if wc.Origin == "" && domain.Origin(ctx) == "" && a.queue != nil && !a.queue.byUser() {
		ctx = domain.WithOrigin(ctx, "app.send")
	}
	ctx = actionhistory.WithWindowContext(ctx, wc)
	if sync {
		ctx = actionhistory.WithWindowAfter(ctx, a.currentWindowContext)
	}
	return ctx
}

func (a *App) canRecordUIEvent() bool {
	if a.store == nil || a.ui == nil || a.frame.active() || a.recordingAction > 0 {
		return false
	}
	return a.ui.settingBool(actionhistory.TrackSetting, true) &&
		a.ui.settingBool(actionhistory.CaptureUITransitionsSetting, true)
}

func (a *App) recordUIEvent(actionID string, args map[string]any, fromPage, targetPage, focusedKind, focusedID string) {
	if !a.canRecordUIEvent() {
		return
	}
	var taskID string
	if focusedKind == "" {
		if rec, ok := a.focusedRecord(); ok {
			focusedKind, focusedID = rec.Kind, rec.ID
		}
	}
	if focusedKind == "task" {
		taskID = focusedID
	}
	ctx := context.Background()
	origin := a.currentOrigin()
	if origin == "" {
		ctx = domain.WithOrigin(ctx, "app.send")
	}
	ctx = actionhistory.WithWindowContext(ctx, actionhistory.WindowContext{
		Page:        cmp.Or(strings.TrimSpace(targetPage), a.currentPageToken()),
		FromPage:    strings.TrimSpace(fromPage),
		FocusedKind: strings.TrimSpace(focusedKind),
		FocusedID:   strings.TrimSpace(focusedID),
		Origin:      origin,
	})
	actionhistory.RecordCall(ctx, a.store, actionID, args, "tui", nil, "", time.Time{}, a.ui.attachedPane(), taskID, a.ui.activeProjectID())
	a.recordedSeq++
}

func (a *App) recordPageSwitch(from, to string) {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" || to == "" || from == to {
		return
	}
	a.recordUIEvent("ui.page.switch", map[string]any{"from": from, "page": to}, from, to, "", "")
}

func (a *App) recordPageOpen(from string, ref domain.Ref) {
	if ref.IsZero() {
		return
	}
	to := a.currentPageToken()
	fromPage := ""
	if from != "" && from != to {
		fromPage = from
	}
	a.recordUIEvent("ui.page.open", map[string]any{"kind": ref.Kind, "id": ref.ID}, fromPage, to, ref.Kind, ref.ID)
}

func (a *App) recordMouseClick(click page.Click) {
	if isCursorOnlyClick(click) && !a.ui.settingBool(actionhistory.IncludeNavigationSetting, false) {
		return
	}
	a.recordUIEvent("ui.mouse.click", map[string]any{
		"kind":   click.Kind,
		"id":     click.ID,
		"double": click.Double,
	}, "", a.currentPageToken(), "", "")
}

func (a *App) recordPageCommand(command, arg string) {
	cmd := strings.TrimSpace(command)
	if cmd == "" {
		return
	}
	if isNavPageCommand(cmd) && !a.ui.settingBool(actionhistory.IncludeNavigationSetting, false) {
		return
	}
	args := map[string]any{"command": cmd}
	if arg = strings.TrimSpace(arg); arg != "" {
		args["arg"] = arg
	}
	a.recordUIEvent(pageCommandAction, args, "", a.currentPageToken(), "", "")
}

func (a *App) recordPagePress(beforePage, keyName string) {
	if afterPage := a.currentPageToken(); beforePage != "" && afterPage != "" && beforePage != afterPage {
		a.recordPageSwitch(beforePage, afterPage)
		return
	}
	keyName = strings.TrimSpace(keyName)
	if keyName == "" {
		return
	}
	if isNavPressKey(keyName) && !a.ui.settingBool(actionhistory.IncludeNavigationSetting, false) {
		return
	}
	a.recordUIEvent(pageCommandAction, map[string]any{"command": "press", "arg": keyName}, "", a.currentPageToken(), "", "")
}

func (a *App) afterPageIntent(in page.Intent, beforeSeq uint64, beforePage string) {
	click, ok := in.(page.Click)
	if !ok || a.recordedSeq != beforeSeq || a.recordingAction > 0 || a.frame.active() {
		return
	}
	if afterPage := a.currentPageToken(); beforePage != "" && afterPage != "" && beforePage != afterPage {
		a.recordPageSwitch(beforePage, afterPage)
		return
	}
	a.recordMouseClick(click)
}

func (a *App) tellPageKey(in page.Intent) bool {
	beforeSeq := a.recordedSeq
	handled := a.tellShown(in)
	if handled && a.recordedSeq == beforeSeq {
		if c, ok := in.(page.Command); ok {
			a.recordPageCommand(c.Name, c.Arg)
		}
	}
	return handled
}

func (a *App) goToFromPage(id pageID) {
	if id != pageDashboard {
		a.closeOverlayFromDeeplink()
	}
	from := a.currentPageToken()
	a.pushNavHistory()
	a.ui.standOn(id)
	a.recordPageSwitch(from, a.currentPageToken())
}

func (a *App) openFromPageTracked(e page.Open) {
	if e.Ref.IsZero() {
		return
	}
	a.closeOverlayFromDeeplink()
	from := a.currentPageToken()
	if !e.NoHistory {
		a.ui.setVimCount(0)
		a.pushNavHistory()
	}
	if e.Missing != nil {
		if _, err := a.stored(a.ctxBG(), e.Ref); err != nil {
			_, _ = a.store.Upsert(domain.WithBackgroundOrigin(a.ctxBG(), "Mabuchii"), e.Ref.Kind, e.Ref.ID, e.Missing)
		}
	}
	done := a.beginRecordingAction()
	// The task hub opens asks directly on their question or decision page.
	if e.NoHistory && page.IsAsk(e.Ref.Kind) {
		if rec, ok := a.lib.storedRecord(e.Ref); ok {
			a.openQuestionsPageFor(rec)
			done()
			a.recordPageOpen(from, e.Ref)
			return
		}
	}
	a.openHomeRef(e.Ref)
	done()
	a.recordPageOpen(from, e.Ref)
}

func isCursorOnlyClick(c page.Click) bool {
	if c.Double {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(c.Kind)) {
	case "", "row", "cell", "region", "term", "noise_free":
		return true
	}
	return false
}

func isNavPageCommand(name string) bool {
	cmd := strings.ToLower(strings.TrimSpace(name))
	switch cmd {
	case "", "up", "down", "left", "right", "first", "last", "next", "prev",
		"scroll", "top", "bottom", "step_left", "step_right", "page_up", "page_down",
		"clear_leader", "nested_nav_focus":
		return true
	}
	for _, prefix := range []string{"screen_", "half_", "scroll_", "cursor_"} {
		if strings.HasPrefix(cmd, prefix) {
			return true
		}
	}
	return false
}

func isNavPressKey(keyName string) bool {
	switch strings.TrimSpace(keyName) {
	case "", "h", "j", "k", "l", "up", "down", "left", "right",
		"pgup", "pgdn", "ctrl+d", "ctrl+u", "home", "end",
		"0", "$", "^", "w", "b", "e", "g", "G", "esc":
		return true
	}
	return false
}
