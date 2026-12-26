package dispatch

import (
	"context"

	"bright/internal/domain"
)

// readPipelineFile adds the pipelines, steps and queues of a file.
func (d *Dispatcher) readPipelineFile(_ context.Context, actionID string, _ map[string]any) (Result, error) {
	return Result{}, domain.NotBuilt(actionID)
}
