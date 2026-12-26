package dispatch

import (
	"context"

	"bright/internal/domain"
)

// dispatchFile changes a file whole.
func (d *Dispatcher) dispatchFile(_ context.Context, actionID string, _ map[string]any) (Result, error) {
	return Result{}, domain.NotBuilt(actionID)
}
