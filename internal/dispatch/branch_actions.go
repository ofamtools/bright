package dispatch

import (
	"context"

	"bright/internal/domain"
)

// dispatchBranch does what git does the same way every time.
func (d *Dispatcher) dispatchBranch(_ context.Context, actionID string, _ map[string]any) (Result, error) {
	return Result{}, domain.NotBuilt(actionID)
}
