package app

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/keymap"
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

// goFromOutside goes to a page, unless the owner types or has something open over the page. Then the
// window stays as it is, and only says which page it is about. The page may be younger than the last
// frame, so the window first reads what others wrote.
func (a *App) goFromOutside(name string) {
	ctx := context.Background()
	_, _ = a.store.CheckOutside(ctx)
	if w := a.reads.shown(); w != nil {
		_ = w.Sync(ctx)
	}
	a.refreshCacheIfNeeded()
	if !a.takesPage() {
		if title, ok := a.pageTitle(name); ok {
			a.ui.setStatus("An agent asks you to look at "+title, false)
		} else {
			a.ui.setStatus("An agent asks for a page that is not there: "+name, true)
		}
		return
	}
	a.queue.asRemote(func() {
		_ = a.runAction("ui.page.goto", map[string]any{"page": name}) // the status line has the error
		a.saveMove()
	})
}

// pageTitle is the title of the page that ui.page.goto opens for a name.
func (a *App) pageTitle(name string) (string, bool) {
	name = strings.TrimSpace(name)
	id := a.ui.shownPage(pageID(strings.ToLower(name)))
	for _, p := range pageOrder {
		if p.id == id || p.num == string(id) {
			return a.ui.mainLabel(p.id, p.label), true
		}
	}
	if title := pageName(id); title != string(id) && id != pageRelease { // one release has no page name
		return title, true
	}
	if custom, ok := strings.CutPrefix(name, "page:"); ok {
		if rec, ok := a.search.pageByID(custom); ok {
			return rec.Title(), true
		}
	}
	l := a.pageOrderView().Layout(a.listedPages())
	if found := l.Find(name); len(found) == 1 {
		if row, ok := l.Row(found[0]); ok {
			return row.Title, true
		}
	}
	for _, aux := range pinnableAuxPages {
		if strings.EqualFold(aux.label, name) {
			return aux.label, true
		}
	}
	for _, rec := range a.lib.customPagesList() {
		if strings.EqualFold(rec.Title(), name) {
			return rec.Title(), true
		}
	}
	return "", false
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
