package pipeline

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// StepSpec defines one step in a deterministic + AI pipeline.
type StepSpec struct {
	ID                 string         `json:"id"`
	Name               string         `json:"name"`
	Kind               string         `json:"kind"` // shell, gate, record, agent
	Command            string         `json:"command,omitempty"`
	Expect             string         `json:"expect,omitempty"`
	Harness            string         `json:"harness,omitempty"`
	Prompt             string         `json:"prompt,omitempty"`
	Action             string         `json:"action,omitempty"`
	Args               map[string]any `json:"args,omitempty"`
	LoopBackTo         string         `json:"loopBackTo,omitempty"`
	MaxRetries         int            `json:"maxRetries,omitempty"`
	AutoFreshRetries   int            `json:"autoFreshRetries,omitempty"`
	SilentAutoRetrySec int            `json:"silentAutoRetrySec,omitempty"`
	RequireCleanTree   bool           `json:"requireCleanTree,omitempty"`
	CommitAfterStep    bool           `json:"commitAfterStep,omitempty"`
	LockedFiles        []string       `json:"lockedFiles,omitempty"`
	ContractSHA        string         `json:"contractSHA,omitempty"`
	domain.StepFields

	ValueEnv []string `json:"-"` // the values of the run that the command names
}

// StepAttempt records one execution of a step so retries keep every earlier try's timing and outcome.
type StepAttempt struct {
	Attempt   int       `json:"attempt"`
	StartedAt time.Time `json:"startedAt,omitzero"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	Status    string    `json:"status"` // passed, failed, cancelled
	WaitMs    int64     `json:"waitMs,omitempty"`
	WorkMs    int64     `json:"workMs,omitempty"`
	Error     string    `json:"error,omitempty"`
	Summary   string    `json:"summary,omitempty"`
}

// Took is how long this attempt ran.
func (a StepAttempt) Took() time.Duration {
	if a.StartedAt.IsZero() || a.EndedAt.IsZero() {
		return time.Duration(a.WaitMs+a.WorkMs) * time.Millisecond
	}
	return max(0, a.EndedAt.Sub(a.StartedAt))
}

// StepResult captures the outcome of a single executed step.
type StepResult struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Kind         string        `json:"kind"`
	Status       string        `json:"status"` // pending, running, needs_input, passed, failed, cancelled
	FailureClass string        `json:"failureClass,omitempty"`
	Output       string        `json:"output"`
	PaneID       string        `json:"paneId,omitempty"`
	Token        string        `json:"token,omitempty"`
	StartedAt    time.Time     `json:"startedAt,omitzero"` // of the last attempt
	EndedAt      time.Time     `json:"endedAt,omitzero"`
	DurationMs   int64         `json:"durationMs,omitempty"` // only in runs from before StartedAt was stored
	Attempts     int           `json:"attempts,omitempty"`
	AttemptLog   []string      `json:"attemptLog,omitempty"`
	History      []StepAttempt `json:"history,omitempty"`
}

// Took is how long the step ran, or has been running at now.
func (r StepResult) Took(now time.Time) time.Duration {
	if r.StartedAt.IsZero() {
		return time.Duration(r.DurationMs) * time.Millisecond
	}
	if !r.EndedAt.IsZero() {
		now = r.EndedAt
	}
	return max(0, now.Sub(r.StartedAt))
}

// TotalTook is how long all recorded attempts of the step ran, plus any in-flight attempt at now.
func (r StepResult) TotalTook(now time.Time) time.Duration {
	if len(r.History) == 0 {
		return r.Took(now)
	}
	var sum time.Duration
	for _, h := range r.History {
		sum += h.Took()
	}
	if !r.StartedAt.IsZero() && r.EndedAt.IsZero() {
		sum += max(0, now.Sub(r.StartedAt))
	}
	return sum
}

// ActionInvoker abstracts catalog action execution so pipeline has zero cyclic imports.
type ActionInvoker func(ctx context.Context, actionID string, args map[string]any) (any, error)

// Engine runs pipelines deterministically in the background, invoking shell/gate/record
// steps natively and delegating AI steps to managed agent panes in the Multiplexer.
// Strictly encapsulated: zero exported fields.
type Engine struct {
	mu              sync.Mutex
	store           *store.Store
	mux             mux.Backend
	invoker         ActionInvoker
	worktreeCreator WorktreeCreator
	gitRunner       GitRunner
	cancels         map[string]context.CancelCauseFunc
	advancers       map[string]chan string
	listens         map[<-chan string]bool // the steps that wait for a word now
	paused          map[string]bool
	resumeCh        map[string]chan struct{}
	fresh           *freshCalls
	ended           map[string]chan struct{} // closed when the run is followed no more
	startMu         sync.Mutex               // held from the look for a run to its record
	turns           *turnKeeper
	goOn            []childRun        // until the step that started them asks for them again
	goesAs          map[string]string // the run that is the answer for an ID that was asked for
	alone           bool              // there can be other programs that run pipelines too
	cleanups        timedCleanups
	stopping        bool
	quit            chan struct{} // closed when Bright stops
	runs            sync.WaitGroup
}

// NewEngine creates a strictly encapsulated Pipeline Engine.
func NewEngine(st *store.Store, m mux.Backend, invoker ActionInvoker) *Engine {
	if lm, ok := m.(*mux.Multiplexer); ok && lm == nil {
		m = nil
	}
	return &Engine{
		store:     st,
		mux:       m,
		invoker:   invoker,
		cancels:   make(map[string]context.CancelCauseFunc),
		advancers: make(map[string]chan string),
		listens:   make(map[<-chan string]bool),
		goesAs:    make(map[string]string),
		quit:      make(chan struct{}),
		paused:    make(map[string]bool),
		resumeCh:  make(map[string]chan struct{}),
		fresh:     newFreshCalls(),
		ended:     make(map[string]chan struct{}),
		turns:     newTurnKeeper(),
	}
}

// SetInvoker sets or updates the catalog action invoker used by `record` steps.
func (e *Engine) SetInvoker(inv ActionInvoker) {
	e.mu.Lock()
	e.invoker = inv
	e.mu.Unlock()
}

// SetWorktreeCreator overrides the git worktree creation command (useful for tests/dry-run).
func (e *Engine) SetWorktreeCreator(fn WorktreeCreator) {
	e.mu.Lock()
	e.worktreeCreator = fn
	e.mu.Unlock()
}

// SetGitRunner overrides git command execution for clean-tree and checkpoint-commit hooks.
func (e *Engine) SetGitRunner(fn GitRunner) {
	e.mu.Lock()
	e.gitRunner = fn
	e.mu.Unlock()
}

// Active is the IDs of the runs that this engine is busy with or waits in.
func (e *Engine) Active() ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Sorted(maps.Keys(e.cancels)), nil
}

// Cancel aborts an in-flight pipeline run by run ID.
func (e *Engine) Cancel(runID string) bool { return e.cancelFor(runID, nil) }

func (e *Engine) cancelFor(runID string, why error) bool {
	e.mu.Lock()
	cancel, ok := e.cancels[runID]
	e.mu.Unlock()
	if ok {
		cancel(why)
	}
	return ok
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for i := range s {
		if max == 0 {
			return s[:i] + "…"
		}
		max--
	}
	return s
}
