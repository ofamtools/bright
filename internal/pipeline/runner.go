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

// RunRequest is a start of a pipeline. Values are what its steps can read as {{name}}.
type RunRequest struct {
	PipelineID string         `json:"pipelineId"`
	TaskID     string         `json:"taskId,omitempty"`
	Values     map[string]any `json:"values,omitempty"`
}

// Starter is optionally implemented by pipeline runners that start a pipeline with values. It
// answers when the run has ended, as RunForTask does.
type Starter interface {
	Start(ctx context.Context, req RunRequest) (domain.Record, error)
}

// Pauser is optionally implemented by pipeline runners (such as *Engine) that support
// pausing and resuming individual runs cleanly between steps.
type Pauser interface {
	Pause(runID string) bool
	Resume(runID string) bool
}

// Follower is optionally implemented by pipeline runners that can say which runs they are
// busy with. A run that is stored as running and is not one of these was left behind.
type Follower interface {
	Active() ([]string, error)
}
