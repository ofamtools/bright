package dispatch

import (
	"context"
	"errors"
	"fmt"
)

// offWindow is for an action that runs on another thread than the window's: the record that
// it is for, and the way to do something on the window's thread.
type offWindow struct {
	record any
	hand   func(run func())
}

type offWindowKey struct{}

// OffWindow marks an action that runs in the background. What it does to the window goes
// through hand, which returns when run is done. Its focus is record, wherever the owner is by
// then.
func OffWindow(ctx context.Context, record any, hand func(run func())) context.Context {
	return context.WithValue(ctx, offWindowKey{}, offWindow{record: record, hand: hand})
}

func (o offWindow) focus() any    { return o.record }
func (o offWindow) do(run func()) { o.hand(run) }

// askWindow lets the open window do an action, if there is one and it knows the action.
func (d *Dispatcher) askWindow(ctx context.Context, actionID string, args map[string]any) (res Result, handled bool, err error) {
	d.mu.RLock()
	hook := d.uiHook
	d.mu.RUnlock()
	if hook == nil {
		return Result{}, false, nil
	}
	ask := func() { res, handled, err = hook(actionID, args) }
	if off, ok := ctx.Value(offWindowKey{}).(offWindow); ok {
		off.do(ask)
	} else {
		ask()
	}
	res.ActionID = actionID
	return res, handled, err
}

func (d *Dispatcher) focusSnapshot(ctx context.Context) any {
	if off, ok := ctx.Value(offWindowKey{}).(offWindow); ok {
		return off.focus()
	}
	d.mu.RLock()
	fn := d.focusProvider
	d.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

// sendToPage has the open windows go to a page, for a caller outside of them. Which pages there are
// only a window knows, so it is the one that tells of a wrong name.
func (d *Dispatcher) sendToPage(page string) (Result, error) {
	windows, ok := d.mux.(interface{ SendPage(string) (int, error) })
	if !ok {
		return Result{}, errors.New("nothing was opened: no window of Mabuchii can be reached from here")
	}
	told, err := windows.SendPage(page)
	if err != nil {
		return Result{}, fmt.Errorf("nothing was opened: %w", err)
	}
	if told == 0 {
		return Result{}, errors.New("nothing was opened: no window of Mabuchii is open")
	}
	text := "Asked the open window to go to " + page
	if told > 1 {
		text = fmt.Sprintf("Asked %d open windows to go to %s", told, page)
	}
	return Result{ActionID: "ui.page.goto", Message: text, Done: map[string]any{"page": page, "delivered": told}}, nil
}
