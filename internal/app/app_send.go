package app

import (
	"fmt"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/keymap"
)

// EnqueueKeys queues decoded keystrokes for execution on the main TUI event loop.
func (a *App) EnqueueKeys(keys []keymap.Key) {
	if len(keys) == 0 {
		return
	}
	cp := append([]keymap.Key(nil), keys...)
	select {
	case a.remoteKeyCh <- cp:
	default:
	}
}

// hearPages lets this window go to a page that somebody asks for from outside, such as an agent.
func (a *App) hearPages() {
	type pageSubscriber interface{ SetPageCallback(func(page string)) }
	if sub, ok := a.mux.(pageSubscriber); ok {
		sub.SetPageCallback(func(page string) {
			a.calls.leave(func() { a.goFromOutside(page) }, a.markDirty)
		})
	}
}

// goFromOutside goes to a page like a click on its tab: what the owner typed into stays behind, and
// gets no more keys. A modal stays open over the page.
func (a *App) goFromOutside(page string) {
	a.queue.asRemote(func() {
		if !a.ui.hasOverlay() {
			a.ui.exitTransientModes()
		}
		_ = a.runAction("ui.page.goto", map[string]any{"page": page}) // the status line has the error
		a.saveMove()
	})
}

func hasAppSendInput(args map[string]any) bool {
	if args == nil {
		return false
	}
	if v, ok := args["text"]; ok && v != nil && fmt.Sprint(v) != "" {
		return true
	}
	switch v := args["keys"].(type) {
	case string:
		return v != ""
	case []string:
		return len(v) > 0
	case []any:
		return len(v) > 0
	}
	return false
}

func (a *App) execAppSend(args map[string]any) (dispatch.Result, error) {
	keys, err := dispatch.ParseAppSendArgs(args)
	if err != nil {
		return dispatch.Result{}, err
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.Name
		a.handleKey(k)
		if a.quit.Load() {
			names = names[:i+1]
			break
		}
	}
	return dispatch.Result{
		Message: fmt.Sprintf("Sent %d key(s): %s", len(names), strings.Join(names, " ")),
		Done: map[string]any{
			"delivered": 1,
			"count":     len(names),
			"keys":      names,
		},
	}, nil
}
