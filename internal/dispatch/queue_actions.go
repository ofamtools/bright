package dispatch

import (
	"context"

	"bright/internal/domain"
)

// dispatchQueue gathers entries and starts a pipeline with them.
func (d *Dispatcher) dispatchQueue(_ context.Context, actionID string, _ map[string]any) (Result, error) {
	return Result{}, domain.NotBuilt(actionID)
}
