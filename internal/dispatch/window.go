package dispatch

import "context"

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
