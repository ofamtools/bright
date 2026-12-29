package pipeline

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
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

	// NoWait answers as soon as the run has its record, instead of when it has ended.
	NoWait bool `json:"noWait,omitempty"`
	// RunID is the ID that the run gets. Asking again with the same one starts nothing: the answer
	// is that run, or the one that it goes on in after a restart, and ErrLeftBehind when it was cut off
	// and nothing goes on with it. Small letters, digits and single - are allowed.
	RunID string `json:"runId,omitempty"`
	// StartedByRunID is the run that has a step which starts this one, if it still goes on. What a
	// step calls inside the engine needs no word of it.
	StartedByRunID string `json:"startedByRunId,omitempty"`
	// After are the IDs of pipelines. With them the run waits only until none of these is at work,
	// whatever else runs, and none of them begins before it.
	After []string `json:"after,omitempty"`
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

// Renewer is optionally implemented by pipeline runners that can take a step from its agent and give
// it to a fresh one.
type Renewer interface {
	FreshAgent(runID, stepID, note string) error
}
