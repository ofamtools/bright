package pipeline

import (
	"context"

	"bright/internal/domain"
)

// Runner abstracts pipeline execution so the TUI, CLI, and MCP can drive either an
// in-process *Engine or the detached bright daemon whose runs survive TUI restarts.
type Runner interface {
	RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error)
	RunAsyncForTask(pipelineID, taskID string)
	Advance(runID, note string) bool
	Cancel(runID string) bool
}
