package dispatch

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// dispatchTurnOfOne lets one at a time have something.
func (d *Dispatcher) dispatchTurnOfOne(_ context.Context, actionID string, _ map[string]any) (Result, error) {
	return Result{}, domain.NotBuilt(actionID)
}
