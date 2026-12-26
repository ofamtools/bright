package pipeline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

// ErrLeftBehind says that a restart cut a run off and that nothing goes on with it.
var ErrLeftBehind = errors.New("a restart of Bright cut this run off, and nothing goes on with it")

type runKey struct{}

// inRun marks what a step of a run calls, so that a run which starts from there knows it.
func inRun(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, runKey{}, runID)
}

// preparedRun is a run that has its record and can begin.
type preparedRun struct {
	pipe       domain.Record
	run        domain.Record
	steps      []StepSpec
	values     map[string]any
	logs       []StepResult
	task       *TaskManifest
	taskID     string
	taskTitle  string
	projID     string
	projTitle  string
	cwd        string
	advance    chan string
	cancelRun  context.CancelFunc
	runContext context.Context // of the steps; it ends when the run is cancelled or left
}

// Run executes a pipeline synchronously (for CLI/MCP/tests) and persists live `run` state.
func (e *Engine) Run(ctx context.Context, pipelineID string) (domain.Record, error) {
	return e.RunForTask(ctx, pipelineID, "")
}

// RunForTask executes a reusable pipeline template against a specific task (optional).
// When taskID is supplied, the task's title, cwd, notes, and subtask tree are bound to the run.
func (e *Engine) RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error) {
	return e.Start(ctx, RunRequest{PipelineID: pipelineID, TaskID: taskID})
}

// RunAsync launches a pipeline off the UI thread and returns immediately.
func (e *Engine) RunAsync(pipelineID string) {
	e.RunAsyncForTask(pipelineID, "")
}

// RunAsyncForTask launches a reusable pipeline against a specific task off the UI thread.
func (e *Engine) RunAsyncForTask(pipelineID, taskID string) {
	go func() {
		_, _ = e.RunForTask(context.Background(), pipelineID, taskID)
	}()
}

// Start runs a pipeline with values that its steps can read as {{name}}.
func (e *Engine) Start(ctx context.Context, req RunRequest) (domain.Record, error) {
	if !e.begin() {
		return domain.Record{}, ErrStopped
	}
	defer e.end()
	if req.NoWait {
		ctx = context.WithoutCancel(ctx) // the run outlives the one who asked
	}
	p, there, err := e.prepareOnce(ctx, req)
	switch {
	case err != nil:
		return domain.Record{}, err
	case p == nil && req.NoWait:
		return e.goesOnAs(ctx, there)
	case p == nil:
		return e.waitFor(ctx, there)
	case req.NoWait:
		if !e.begin() {
			e.leave(p)
			return p.run, ErrStopped
		}
		run := p.run // the run goes on changing its own
		go func() {
			defer e.end()
			_, _ = e.execute(ctx, p)
		}()
		return run, nil
	}
	return e.execute(ctx, p)
}

// prepareOnce makes the record of a run. When there is one with the ID that was asked for, that is
// the answer, and nothing starts. Only one start at a time looks and makes.
func (e *Engine) prepareOnce(ctx context.Context, req RunRequest) (*preparedRun, domain.Record, error) {
	e.startMu.Lock()
	defer e.startMu.Unlock()
	if req.RunID != "" {
		// The folder of a run has the ID as its name.
		if slugify(req.RunID) != req.RunID {
			return nil, domain.Record{}, fmt.Errorf("a run cannot have the ID %q: only small letters, digits and single - between them are allowed", req.RunID)
		}
		there, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: req.RunID})
		if err == nil {
			if of := there.StringProp("pipelineId"); of != req.PipelineID {
				return nil, there, fmt.Errorf("the run %s is there already, of the pipeline %s", req.RunID, of)
			}
			return nil, there, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return nil, there, err
		}
	}
	p, err := e.prepare(ctx, req)
	return p, domain.Record{}, err
}

func (e *Engine) prepare(ctx context.Context, req RunRequest) (*preparedRun, error) {
	pipelineID, taskID := req.PipelineID, req.TaskID
	// Guard against recursive pipeline self-invocation before creating a new run record.
	if _, err := EnterCall(ctx, "pipeline:"+pipelineID, DefaultMaxCallDepth); err != nil {
		return nil, err
	}
	pipeRec, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipelineID})
	if err != nil {
		return nil, fmt.Errorf("load pipeline %s: %w", pipelineID, err)
	}
	steps := enrichStepsFromStore(ctx, e.store, LoadSteps(ctx, e.store, pipeRec))
	if err := cmp.Or(answersNotBuilt(steps), runsNotBuilt(pipeRec)); err != nil {
		return nil, err
	}
	values, err := plainValues(req.Values)
	if err != nil {
		return nil, err
	}
	if err := missingValue(steps, values); err != nil {
		return nil, err
	}
	if taskID == "" {
		taskID = pipeRec.StringProp("taskId")
	}
	p := &preparedRun{
		pipe: pipeRec, steps: steps, values: values, taskID: taskID,
		cwd:     pipeRec.StringProp("cwd"),
		task:    BuildTaskManifest(ctx, e.store, taskID),
		advance: make(chan string, 1),
	}
	if p.task != nil {
		p.taskTitle = p.task.Title
		p.cwd = cmp.Or(p.task.Cwd, p.cwd)
	}
	p.logs = make([]StepResult, len(steps))
	for i, st := range steps {
		p.logs[i] = StepResult{ID: st.ID, Name: st.Name, Kind: st.Kind, Status: "pending"}
	}

	runProps := map[string]any{
		"title":       pipeRec.Title(),
		"pipelineId":  pipelineID,
		"taskId":      taskID,
		"status":      "running",
		"currentStep": firstStepName(steps),
		"summary":     "Running deterministic & AI steps...",
		"stepLogs":    slices.Clone(p.logs),
	}
	if len(values) > 0 {
		runProps["values"] = values
	}
	if by := e.startedBy(ctx, req); by != "" {
		runProps["startedByRunId"] = by
	}
	if p.taskTitle != "" {
		runProps["taskTitle"] = p.taskTitle
		runProps["title"] = pipeRec.Title() + " · " + p.taskTitle
	}
	if p.run, err = e.store.Create(ctx, "run", req.RunID, runProps); err != nil {
		return nil, err
	}
	_, _ = e.store.Patch(store.Automatic(ctx), pipeRec.Ref(), map[string]any{
		"status":    "running",
		"lastRunId": p.run.ID,
	})
	_, _ = e.store.Relate(ctx, p.run.Ref(), "executes", pipeRec.Ref(), nil)
	if taskID != "" {
		_, _ = e.store.Relate(ctx, p.run.Ref(), "tracks", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	p.projID, p.projTitle = resolveRunProject(ctx, e.store, taskID, pipelineID)
	if p.projID != "" {
		_, _ = e.store.Relate(ctx, p.run.Ref(), "in_project", domain.Ref{Kind: "project", ID: p.projID}, nil)
		if p.cwd == "" {
			if pRec, perr := e.store.Get(ctx, domain.Ref{Kind: "project", ID: p.projID}); perr == nil {
				p.cwd = strings.TrimSpace(pRec.StringProp("cwd"))
			}
		}
	}
	p.runContext, p.cancelRun = e.track(ctx, p.run.ID, p.advance)
	return p, nil
}

// startedBy is the run that has a step which starts this one. One that is told from outside counts
// only while it goes on: a pane keeps the ID of its run in its environment for ever.
func (e *Engine) startedBy(ctx context.Context, req RunRequest) string {
	if id, ok := ctx.Value(runKey{}).(string); ok {
		return id
	}
	if req.StartedByRunID == "" {
		return ""
	}
	run, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: req.StartedByRunID})
	if err != nil || domain.RunEnded(run) {
		return ""
	}
	return run.ID
}

// goesOnAs is the run itself, or the one that a restart made of it.
func (e *Engine) goesOnAs(ctx context.Context, run domain.Record) (domain.Record, error) {
	for seen := map[string]bool{}; !seen[run.ID]; {
		seen[run.ID] = true
		next, err := e.store.List(ctx, domain.Query{Kind: "run", Filters: map[string]string{"goesOnFrom": run.ID}, IncludeArchived: true})
		if err != nil {
			return run, err
		}
		if len(next) > 0 {
			run = next[0]
		}
	}
	return e.store.Get(ctx, run.Ref())
}

// waitFor answers when a run that somebody else started has ended.
func (e *Engine) waitFor(ctx context.Context, run domain.Record) (domain.Record, error) {
	for {
		e.mu.Lock()
		ended := e.ended[run.ID]
		stopping := e.stopping
		e.mu.Unlock()
		if ended != nil {
			select {
			case <-ended:
				continue
			case <-ctx.Done():
				return run, ctx.Err()
			}
		}
		now, err := e.goesOnAs(ctx, run)
		switch {
		case err != nil:
			return run, err
		case domain.RunEnded(now):
			return now, nil
		case stopping:
			return now, ErrStopped
		case now.ID == run.ID:
			return now, fmt.Errorf("run %s: %w", now.ID, ErrLeftBehind)
		}
		run = now
	}
}
