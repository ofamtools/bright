package dispatch

import (
	"context"

	"ofam.dev/mabuchii/internal/dailysessions/nightly"
)

func (d *Dispatcher) dispatchDailySessions(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	out, err := nightly.RunActionWithWebBase(ctx, d.store, d.mux, actionID, args, d.activeWebURL())
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: out.Message, Done: out.Done, UIEffect: out.UIEffect, Meta: out.Meta}, nil
}
