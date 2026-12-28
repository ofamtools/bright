package dispatch

import (
	"context"

	"bright/internal/dailysessions/nightly"
)

func (d *Dispatcher) dispatchDailySessions(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	msg, done, uiEffect, err := nightly.RunAction(ctx, d.store, d.mux, actionID, args)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: msg, Done: done, UIEffect: uiEffect}, nil
}
