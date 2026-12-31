package pipeline

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// ErrLeftBehind says that a restart cut a run off and that nothing goes on with it.
var ErrLeftBehind = errors.New("a restart of Mabuchii cut this run off, and nothing goes on with it")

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
	turn       *turn
	unlock     func()
	called     func() // the step that started it waits for it no more
	advance    chan string
	cancelRun  context.CancelFunc
	runContext context.Context // of the steps; it ends when the run is cancelled or left

	savedMemory string
	goesOn      *atWork // the step at which it begins, after a restart
}

// WithoutDaemon says that this engine is not that of the daemon, so that another program can run
// pipelines at the same time. It refuses those that must not run beside others.
func (e *Engine) WithoutDaemon() *Engine {
	e.startMu.Lock()
	defer e.startMu.Unlock()
	e.alone = true
	return e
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
		_, _ = e.RunForTask(domain.WithBackgroundOrigin(context.Background(), "Pipeline"), pipelineID, taskID)
	}()
}

// Start runs a pipeline with values that its steps can read as {{name}}.
func (e *Engine) Start(ctx context.Context, req RunRequest) (domain.Record, error) {
	if !e.begin() {
		return domain.Record{}, ErrStopped
	}
	defer e.end()
	if req.NoWait {
		ctx = callerpane.Without(context.WithoutCancel(ctx)) // the run outlives the one who asked
	}
	p, there, err := e.prepareOnce(ctx, req)
	if err != nil {
		return domain.Record{}, err
	}
	if p != nil {
		defer p.called()
	} else if from := e.waiter(ctx, req); from != "" {
		defer e.turns.call(from, there.ID)()
	}
	switch {
	case p == nil && req.NoWait:
		return e.store.RunNow(ctx, there.ID)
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

// prepareOnce makes the record of a run. When there is one with the ID that was asked for, or one
// that waits for its turn and would do the same, that is the answer, and nothing starts. Only one
// start at a time looks and makes.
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
		if id := e.goesAs[req.RunID]; id != "" { // it asks once more, after it lost the connection
			there, err = e.store.RunNow(ctx, id)
			return nil, there, err
		}
	}
	if there, ok := e.goesOnFor(ctx, req); ok {
		if req.RunID != "" {
			e.goesAs[req.RunID] = there.ID
		}
		return nil, there, nil
	}
	p, err := e.prepare(ctx, req, nil, nil)
	if same, ok := errors.AsType[sameWaits](err); ok {
		there, err := e.askedAgain(ctx, req, same.runID)
		return nil, there, err
	}
	return p, domain.Record{}, err
}

// askedAgain is the run that waits already and does for this start too. It belongs from now on to
// the run that asked last, when the one that started it is over: people look for it there.
func (e *Engine) askedAgain(ctx context.Context, req RunRequest, runID string) (domain.Record, error) {
	ctx = domain.WithBackgroundOrigin(ctx, "Pipeline")
	run, err := e.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
	if err == nil && len(req.After) > 0 {
		if run, err = e.store.Patch(store.Automatic(ctx), run.Ref(), map[string]any{"after": req.After}); err == nil {
			e.turns.waitOnlyFor(runID, req.After)
		}
	}
	by := e.startedBy(ctx, req)
	if err != nil || by == "" {
		return run, err
	}
	if was := run.StringProp("startedByRunId"); was != "" {
		if first, err := e.store.RunNow(ctx, was); err == nil && !domain.RunEnded(first) {
			return run, nil
		}
	}
	return e.store.Patch(store.Automatic(ctx), run.Ref(), map[string]any{"startedByRunId": by})
}

// sameWaits is why no new run was made.
type sameWaits struct{ runID string }

func (s sameWaits) Error() string { return "the run " + s.runID + " waits already" }

// prepare makes the record of a run and lets it follow the others. With old it goes on from that
// one: with its steps, its counts and its worktree, and with work at the step that is still at work.
func (e *Engine) prepare(ctx context.Context, req RunRequest, old *domain.Record, work *atWork) (*preparedRun, error) {
	pipelineID, taskID := req.PipelineID, req.TaskID
	// Guard against recursive pipeline self-invocation before creating a new run record.
	if _, err := EnterCall(ctx, "pipeline:"+pipelineID, DefaultMaxCallDepth); err != nil {
		return nil, err
	}
	pipeRec, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipelineID})
	if err != nil {
		return nil, fmt.Errorf("load pipeline %s: %w", pipelineID, err)
	}
	var steps []StepSpec
	if old != nil {
		steps = ParseSteps(*old)
	}
	if len(steps) == 0 { // also after a run from before they were saved
		steps = enrichStepsFromStore(ctx, e.store, LoadSteps(ctx, e.store, pipeRec))
	}
	if err := checkSteps(steps); err != nil {
		return nil, err
	}
	values, err := plainValues(req.Values)
	if err != nil {
		return nil, err
	}
	fields := domain.ReadPipelineFields(pipeRec)
	if e.alone && fields.Runs != domain.RunsAny {
		return nil, fmt.Errorf("the pipeline %q says runs: %s, and only the daemon can see to that. Start it with: mabu daemon start", pipeRec.Title(), fields.Runs)
	}
	if old == nil { // one that goes on began without what its pipeline needs since then
		if err := needsValues(pipeRec.Title(), fields.Needs, values); err != nil {
			return nil, err
		}
	}
	if err := missingValue(steps, values); err != nil {
		return nil, err
	}
	startedBy := e.startedBy(ctx, req)
	if taskID == "" {
		taskID = strings.TrimSpace(domain.FormatValue(values["taskId"]))
	}
	if taskID == "" && startedBy != "" {
		if parentRun, perr := e.store.Get(ctx, domain.Ref{Kind: "run", ID: startedBy}); perr == nil {
			taskID = strings.TrimSpace(parentRun.StringProp("taskId"))
		}
	}
	if taskID == "" {
		taskID = pipeRec.StringProp("taskId")
	}
	if same, ok := e.turns.sameWaits(pipelineID, fields.Runs, whatIsAsked(taskID, values)); ok && old == nil {
		return nil, sameWaits{same}
	}
	p := &preparedRun{
		called: func() {},
		pipe:   pipeRec, steps: steps, values: values, taskID: taskID,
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
	if work != nil {
		work.restore(p, *old)
	}

	runProps := map[string]any{
		"title":       pipeRec.Title(),
		"pipelineId":  pipelineID,
		"taskId":      taskID,
		"status":      "running",
		"currentStep": firstStepName(steps),
		"summary":     "Running deterministic & AI steps...",
		"stepLogs":    slices.Clone(p.logs),
		"steps":       steps,
	}
	if work != nil {
		runProps["currentStep"] = work.name()
		runProps["summary"] = "Goes on with " + work.name() + " after a restart of Mabuchii"
	}
	if len(values) > 0 {
		runProps["values"] = values
	}
	after := req.After
	if len(after) == 0 {
		after, _ = e.turns.waitsOnlyFor(pipelineID) // of the one that it takes the place of
	}
	if len(after) > 0 {
		runProps["after"] = after
	}
	if startedBy != "" {
		runProps["startedByRunId"] = startedBy
	}
	if p.taskTitle != "" {
		runProps["taskTitle"] = p.taskTitle
		runProps["title"] = pipeRec.Title() + " · " + p.taskTitle
	}
	if old != nil {
		maps.Copy(runProps, fromBefore(*old, work))
	}
	if by := runProps["startedByRunId"]; by != nil && old != nil {
		if now, err := e.store.RunNow(ctx, domain.FormatValue(by)); err == nil { // it goes on under another ID too
			runProps["startedByRunId"] = now.ID
		}
	}
	req.RunID = cmp.Or(req.RunID, domain.NewID("run"))
	if p.unlock, err = e.lockRun(req.RunID); err != nil {
		return nil, err
	}
	if old != nil {
		err = takesFilesOf(RunArtifactsDir(e.store, old.ID), RunArtifactsDir(e.store, req.RunID))
	}
	pipeCtx := domain.WithBackgroundOrigin(ctx, "Pipeline")
	if err == nil {
		p.run, err = e.store.Create(pipeCtx, "run", req.RunID, runProps)
	}
	if err != nil {
		p.unlock()
		return nil, err
	}
	_, _ = e.store.Patch(store.Automatic(pipeCtx), pipeRec.Ref(), map[string]any{
		"status":    "running",
		"lastRunId": p.run.ID,
	})
	_, _ = e.store.Relate(pipeCtx, p.run.Ref(), "executes", pipeRec.Ref(), nil)
	if by := p.run.StringProp("startedByRunId"); by != "" {
		_, _ = e.store.Relate(pipeCtx, p.run.Ref(), "child_of", domain.Ref{Kind: "run", ID: by}, nil)
	}
	if taskID != "" {
		_, _ = e.store.Relate(pipeCtx, p.run.Ref(), "tracks", domain.Ref{Kind: "task", ID: taskID}, nil)
		if rootID, ok := e.store.DispatchedParentTask(pipeCtx, taskID); ok {
			_, _ = e.store.Relate(pipeCtx, p.run.Ref(), "tracks", domain.Ref{Kind: "task", ID: rootID}, nil)
		}
	}
	p.projID, p.projTitle = resolveRunProject(pipeCtx, e.store, taskID, pipelineID)
	if p.projID != "" {
		_, _ = e.store.Relate(pipeCtx, p.run.Ref(), "in_project", domain.Ref{Kind: "project", ID: p.projID}, nil)
		if p.cwd == "" {
			if pRec, perr := e.store.Get(pipeCtx, domain.Ref{Kind: "project", ID: p.projID}); perr == nil {
				p.cwd = strings.TrimSpace(pRec.StringProp("cwd"))
			}
		}
	}
	if old != nil {
		e.takeWorktree(pipeCtx, *old, p)
	}
	p.runContext, p.cancelRun = e.track(pipeCtx, p.run.ID, p.advance)
	if from := e.waiter(ctx, req); from != "" {
		p.called = e.turns.call(from, p.run.ID)
	}
	p.turn = newTurn(p)
	p.turn.pause(old != nil && work == nil && old.StringProp("status") == "paused")
	if older := e.turns.enter(p.turn); older != "" {
		e.cancelFor(older, tookItsPlace{p.run.ID})
	}
	if why := e.turns.reasonOf(p.turn); why != "" {
		if run, err := e.store.Patch(store.Automatic(ctx), p.run.Ref(), map[string]any{"status": "queued", "summary": why}); err == nil {
			p.run = run
		}
	}
	return p, nil
}

// RunOf is the run whose step calls an action, or empty when none does.
func RunOf(ctx context.Context) string {
	id, _ := ctx.Value(runKey{}).(string)
	return id
}

// waiter is the run that has a step which waits for the end of the one that it starts.
func (e *Engine) waiter(ctx context.Context, req RunRequest) string {
	if req.NoWait {
		return ""
	}
	return e.startedBy(ctx, req)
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
	run, err := e.store.RunNow(ctx, req.StartedByRunID)
	if err != nil || domain.RunEnded(run) {
		return ""
	}
	return run.ID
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
		now, err := e.store.RunNow(ctx, run.ID)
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
