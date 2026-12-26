package pipeline

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

// StepSpec defines one step in a deterministic + AI pipeline.
type StepSpec struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Kind             string         `json:"kind"` // shell, gate, record, agent
	Command          string         `json:"command,omitempty"`
	Expect           string         `json:"expect,omitempty"`
	Harness          string         `json:"harness,omitempty"`
	Prompt           string         `json:"prompt,omitempty"`
	Action           string         `json:"action,omitempty"`
	Args             map[string]any `json:"args,omitempty"`
	LoopBackTo       string         `json:"loopBackTo,omitempty"`
	MaxRetries       int            `json:"maxRetries,omitempty"`
	RequireCleanTree bool           `json:"requireCleanTree,omitempty"`
	CommitAfterStep  bool           `json:"commitAfterStep,omitempty"`
	LockedFiles      []string       `json:"lockedFiles,omitempty"`
	ContractSHA      string         `json:"contractSHA,omitempty"`
}

// StepResult captures the outcome of a single executed step.
type StepResult struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"` // pending, running, needs_input, passed, failed, cancelled
	Output     string    `json:"output"`
	PaneID     string    `json:"paneId,omitempty"`
	Token      string    `json:"token,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitzero"` // of the last attempt
	EndedAt    time.Time `json:"endedAt,omitzero"`
	DurationMs int64     `json:"durationMs,omitempty"` // only in runs from before StartedAt was stored
	Attempts   int       `json:"attempts,omitempty"`
	AttemptLog []string  `json:"attemptLog,omitempty"`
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

// StepSignalID returns the deterministic store record ID for a run+step completion signal.
func StepSignalID(runID, stepID string) string {
	return runID + ":" + stepID
}

func newStepToken() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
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
	paused          map[string]bool
	resumeCh        map[string]chan struct{}
	cleanups        timedCleanups
	stopping        bool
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
		paused:    make(map[string]bool),
		resumeCh:  make(map[string]chan struct{}),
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

// Run executes a pipeline synchronously (for CLI/MCP/tests) and persists live `run` state.
func (e *Engine) Run(ctx context.Context, pipelineID string) (domain.Record, error) {
	return e.RunForTask(ctx, pipelineID, "")
}

// RunForTask executes a reusable pipeline template against a specific task (optional).
// When taskID is supplied, the task's title, cwd, notes, and subtask tree are bound to the run.
func (e *Engine) RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error) {
	if !e.begin() {
		return domain.Record{}, errStopped
	}
	defer e.end()
	// Guard against recursive pipeline self-invocation before creating a new run record.
	if _, err := EnterCall(ctx, "pipeline:"+pipelineID, DefaultMaxCallDepth); err != nil {
		return domain.Record{}, err
	}
	pipeRec, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipelineID})
	if err != nil {
		return domain.Record{}, fmt.Errorf("load pipeline %s: %w", pipelineID, err)
	}
	steps := enrichStepsFromStore(ctx, e.store, LoadSteps(ctx, e.store, pipeRec))
	if taskID == "" {
		taskID = pipeRec.StringProp("taskId")
	}
	cwd := pipeRec.StringProp("cwd")
	taskTitle := ""
	taskSnap := BuildTaskManifest(ctx, e.store, taskID)
	if taskSnap != nil {
		taskTitle = taskSnap.Title
		if taskSnap.Cwd != "" {
			cwd = taskSnap.Cwd
		}
	}

	logs := make([]StepResult, len(steps))
	for i, st := range steps {
		logs[i] = StepResult{ID: st.ID, Name: st.Name, Kind: st.Kind, Status: "pending"}
	}

	runProps := map[string]any{
		"title":       pipeRec.Title(),
		"pipelineId":  pipelineID,
		"taskId":      taskID,
		"status":      "running",
		"currentStep": firstStepName(steps),
		"summary":     "Running deterministic & AI steps...",
		"stepLogs":    logs,
	}
	if taskTitle != "" {
		runProps["taskTitle"] = taskTitle
		runProps["title"] = pipeRec.Title() + " · " + taskTitle
	}
	runRec, err := e.store.Create(ctx, "run", "", runProps)
	if err != nil {
		return domain.Record{}, err
	}
	_, _ = e.store.Patch(store.Automatic(ctx), pipeRec.Ref(), map[string]any{
		"status":    "running",
		"lastRunId": runRec.ID,
	})
	_, _ = e.store.Relate(ctx, runRec.Ref(), "executes", pipeRec.Ref(), nil)
	if taskID != "" {
		_, _ = e.store.Relate(ctx, runRec.Ref(), "tracks", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	projID, projTitle := resolveRunProject(ctx, e.store, taskID, pipelineID)
	if projID != "" {
		_, _ = e.store.Relate(ctx, runRec.Ref(), "in_project", domain.Ref{Kind: "project", ID: projID}, nil)
		if cwd == "" {
			if pRec, perr := e.store.Get(ctx, domain.Ref{Kind: "project", ID: projID}); perr == nil && strings.TrimSpace(pRec.StringProp("cwd")) != "" {
				cwd = pRec.StringProp("cwd")
			}
		}
	}

	advanceCh := make(chan string, 1)
	runCtx, cancel := e.track(ctx, runRec.ID, advanceCh)
	e.mu.Lock()
	wtCreator := e.worktreeCreator
	gitRunner := e.gitRunner
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.cancels, runRec.ID)
		delete(e.advancers, runRec.ID)
		delete(e.paused, runRec.ID)
		if ch := e.resumeCh[runRec.ID]; ch != nil {
			close(ch)
			delete(e.resumeCh, runRec.ID)
		}
		e.mu.Unlock()
	}()

	// Automatic git worktree isolation when enabled and not already running inside a worktree.
	wtOutcome := prepareAutoWorktree(ctx, e.store, pipeRec, runRec, taskID, taskTitle, cwd, wtCreator)
	if wtOutcome.Created && wtOutcome.WorktreePath != "" {
		cwd = wtOutcome.WorktreePath
		if refreshed, rerr := e.store.Get(ctx, runRec.Ref()); rerr == nil {
			runRec = refreshed
		}
	}

	artifactsDir := RunArtifactsDir(e.store, runRec.ID)
	manifest := RunManifest{
		RunID:        runRec.ID,
		PipelineID:   pipelineID,
		TaskID:       taskID,
		TaskTitle:    taskTitle,
		ProjectID:    projID,
		ProjectTitle: projTitle,
		Task:         taskSnap,
		Cwd:          cwd,
		RepoID:       wtOutcome.RepoID,
		WorktreeID:   wtOutcome.WorktreeID,
		WorktreePath: wtOutcome.WorktreePath,
		Branch:       wtOutcome.Branch,
		ArtifactsDir: artifactsDir,
		Steps:        make([]StepArtifactEntry, len(steps)),
	}
	for i, stp := range steps {
		manifest.Steps[i] = StepArtifactEntry{
			Index:  i + 1,
			StepID: stp.ID,
			Name:   stp.Name,
			Kind:   stp.Kind,
			Status: "pending",
		}
	}
	manifestPath := WriteManifest(artifactsDir, manifest)
	_, _ = e.store.Patch(store.Automatic(ctx), runRec.Ref(), map[string]any{
		"artifactsDir": artifactsDir,
		"manifestPath": manifestPath,
	})

	prevOutputPath := ""
	finalStatus := "passed"
	finalSummary := fmt.Sprintf("Completed all %d steps.", len(steps))

	guard, preflightErr := newContractGuard(ctx, e.store, pipeRec, runRec, cwd, steps, gitRunner)
	seqScope := Scope{
		Args: map[string]any{
			"pipelineId": pipelineID,
			"taskId":     taskID,
			"runId":      runRec.ID,
			"cwd":        cwd,
		},
		Task:   taskSnap,
		Record: pipeRec,
	}
	retriesByStep := make(map[int]int)
	var seqErr error
	if preflightErr != nil {
		finalStatus = "failed"
		finalSummary = preflightErr.Error()
	} else {
		for startIdx := 0; startIdx < len(steps); {
			loopNextIdx := -1
			loopLastOutput := ""
			var segRes SequenceResult
			segRes, seqErr = RunSequence(runCtx, steps[startIdx:], SequenceOptions{
				CallerID: "pipeline:" + pipelineID,
				Scope:    seqScope,
				BeforeStep: func(stepCtx context.Context, localIdx int, step StepSpec, sc *Scope) {
					i := startIdx + localIdx
					if err := e.waitIfPaused(stepCtx, runRec.Ref(), step.Name, logs); err != nil {
						return
					}
					manifest = refreshManifest(ctx, e.store, manifest, cwd)
					manifest.Steps[i].Status = "running"
					manifestPath = WriteManifest(artifactsDir, manifest)

					logs[i].StartedAt, logs[i].EndedAt = time.Now().UTC(), time.Time{}
					logs[i].Status = "running"
					logs[i].Attempts++
					e.persistRun(ctx, runRec.Ref(), "running", step.Name, "Executing "+step.Name, logs)

					if manifest.Task != nil {
						sc.Task = manifest.Task
					}
					sc.Legacy = pipelineLegacyVars(manifest, pipeRec.Title(), sc.LastOutput, manifestPath, prevOutputPath)
				},
				ExecStep: func(stepCtx context.Context, localIdx int, expanded StepSpec, sc Scope) (any, string, error) {
					i := startIdx + localIdx
					stepCwd := domain.ResolveCwd(manifest.Cwd)
					stepLocked, stepSHA, err := guard.preStep(stepCtx, stepCwd, expanded)
					if err != nil {
						return nil, "", err
					}
					onProgress := func(stepStatus, paneID, token, summary, output string) {
						if stepStatus != "" {
							guard.waits(stepCtx, stepStatus == "needs_input")
							logs[i].Status = stepStatus
						}
						if paneID != "" {
							logs[i].PaneID = paneID
						}
						if token != "" {
							logs[i].Token = token
						}
						if output != "" {
							logs[i].Output = truncate(output, 2000)
						}
						runSt := "running"
						if stepStatus == "needs_input" {
							runSt = "needs_input"
						}
						if e.IsPaused(runRec.ID) { // it holds before the next step, and says so until then
							runSt = "paused"
						}
						e.persistRun(ctx, runRec.Ref(), runSt, expanded.Name, summary, logs)
					}
					handoff := stepHandoff{
						stepIndex:      i,
						manifest:       manifest,
						manifestPath:   manifestPath,
						prevOutputPath: prevOutputPath,
					}
					data, out, err := e.executeWhenAllowed(stepCtx, expanded, pipeRec.Title(), sc.LastOutput, handoff, advanceCh, onProgress)
					if derr := guard.stepDone(stepCtx); err == nil {
						err = derr
					}
					if err != nil {
						return data, out, err
					}
					// The step can have made a worktree for the run, and the work is there then.
					nowCwd := domain.ResolveCwd(refreshManifest(ctx, e.store, manifest, cwd).Cwd)
					out, err = guard.postStep(stepCtx, stepCwd, nowCwd, manifest.RunID, expanded, stepLocked, stepSHA, &logs[i], out)
					if err != nil {
						return nil, "", err
					}
					return data, out, nil
				},
				AfterStep: func(_ context.Context, localIdx int, step StepSpec, outcome StepOutcome, stepErr error) {
					if left(runCtx) {
						return
					}
					i := startIdx + localIdx
					logs[i].EndedAt = time.Now().UTC()
					logs[i].Output = truncate(outcome.Output, 2000)

					outFile := WriteStepOutput(artifactsDir, i, step.ID, step.Name, outcome.Output)
					manifest.Steps[i].OutputPath = outFile
					if sig, serr := e.store.Get(ctx, domain.Ref{Kind: "step_signal", ID: StepSignalID(runRec.ID, step.ID)}); serr == nil {
						if sigArts := ParseArtifactPaths(sig.Props["artifacts"]); len(sigArts) > 0 {
							manifest.Steps[i].Artifacts = sigArts
						}
					}
					if outFile != "" {
						_ = RegisterArtifacts(ctx, e.store, runRec.ID, manifest.TaskID, logs[i].PaneID, step.ID, []string{outFile})
					}
					manifest.Steps[i].Summary = truncate(strings.TrimSpace(outcome.Output), 500)
					manifest = refreshManifest(ctx, e.store, manifest, cwd)

					if runCtx.Err() != nil {
						logs[i].Status = "cancelled"
						logs[i].AttemptLog = append(logs[i].AttemptLog, fmt.Sprintf("attempt %d: cancelled", logs[i].Attempts))
						manifest.Steps[i].Status = "cancelled"
						WriteManifest(artifactsDir, manifest)
						finalStatus = "cancelled"
						finalSummary = "Cancelled during " + step.Name
						e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
						return
					}
					if stepErr != nil {
						if targetIdx, retryNum, limit, ok := tryStepLoopBack(steps, i, stepErr, retriesByStep, logs, &manifest); ok {
							WriteManifest(artifactsDir, manifest)
							loopNextIdx = targetIdx
							loopLastOutput = outcome.Output
							e.persistRun(ctx, runRec.Ref(), "running", steps[targetIdx].Name,
								fmt.Sprintf("Looping back from %s to %s (retry %d/%d)", step.Name, steps[targetIdx].Name, retryNum, limit), logs)
							return
						}
						logs[i].Status = "failed"
						manifest.Steps[i].Status = "failed"
						WriteManifest(artifactsDir, manifest)
						if logs[i].Output == "" {
							logs[i].Output = stepErr.Error()
						}
						finalStatus = "failed"
						finalSummary = fmt.Sprintf("Failed at %s: %v", step.Name, stepErr)
						e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
						return
					}
					logs[i].Status = "passed"
					logs[i].AttemptLog = append(logs[i].AttemptLog, fmt.Sprintf("attempt %d: passed", logs[i].Attempts))
					manifest.Steps[i].Status = "passed"
					WriteManifest(artifactsDir, manifest)
					prevOutputPath = outFile
					nextRunStatus := "running"
					nextSummary := "Passed " + step.Name
					if e.IsPaused(runRec.ID) {
						nextRunStatus = "paused"
						nextSummary = "Paused after " + step.Name + " — press P or run pipeline.resume to continue"
					}
					e.persistRun(ctx, runRec.Ref(), nextRunStatus, step.Name, nextSummary, logs)
				},
			})
			seqScope.Last = segRes.Last
			seqScope.LastOutput = segRes.Output
			if loopNextIdx >= 0 && runCtx.Err() == nil {
				if loopLastOutput != "" {
					seqScope.LastOutput = loopLastOutput
				}
				startIdx = loopNextIdx
				finalStatus = "passed"
				finalSummary = fmt.Sprintf("Completed all %d steps.", len(steps))
				seqErr = nil
				continue
			}
			break
		}
	}
	if left(runCtx) {
		return runRec, errStopped
	}
	if seqErr != nil && finalStatus == "passed" {
		if runCtx.Err() != nil {
			finalStatus = "cancelled"
			finalSummary = "Cancelled"
		} else {
			finalStatus = "failed"
			finalSummary = seqErr.Error()
		}
	}

	updatedRun, err := e.store.Patch(store.Automatic(ctx), runRec.Ref(), map[string]any{
		"status":      finalStatus,
		"currentStep": "",
		"summary":     finalSummary,
		"stepLogs":    logs,
	})
	_, _ = e.store.Patch(store.Automatic(ctx), pipeRec.Ref(), map[string]any{
		"status":    finalStatus,
		"lastRunId": runRec.ID,
	})
	// Schedule delayed safe auto-cleanup of registered worktree when the run passes!
	if finalStatus == "passed" {
		if wtID := updatedRun.StringProp("worktreeId"); wtID != "" {
			delay := e.worktreeCleanupDelay(ctx)
			if delay > 0 {
				e.cleanups.schedule(e.store, wtID, delay)
			}
		}
	}
	if err != nil {
		return runRec, err
	}
	return updatedRun, nil
}

func (e *Engine) worktreeCleanupDelay(ctx context.Context) time.Duration {
	if e.store == nil {
		return 300 * time.Second
	}
	rec, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: "pipeline.worktree_cleanup_delay_sec"})
	if err != nil {
		return 300 * time.Second
	}
	sec := rec.IntProp("value")
	if sec == 0 {
		if v := strings.TrimSpace(rec.StringProp("value")); v == "0" {
			return 0
		}
		if parsed, perr := strconv.Atoi(strings.TrimSpace(rec.StringProp("value"))); perr == nil {
			sec = parsed
		}
	}
	if sec <= 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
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

// Active is the IDs of the runs that this engine is busy with or waits in.
func (e *Engine) Active() ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Sorted(maps.Keys(e.cancels)), nil
}

// Cancel aborts an in-flight pipeline run by run ID.
func (e *Engine) Cancel(runID string) bool {
	e.mu.Lock()
	cancel, ok := e.cancels[runID]
	e.mu.Unlock()
	if ok {
		cancel(nil)
	}
	return ok
}

// Advance approves or completes the currently waiting step (agent step or QA gate)
// of an active pipeline run so execution advances serially to the next stage.
func (e *Engine) Advance(runID, note string) bool {
	e.mu.Lock()
	ch, ok := e.advancers[runID]
	e.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- note:
		return true
	default:
		return false
	}
}

type stepHandoff struct {
	stepIndex      int
	manifest       RunManifest
	manifestPath   string
	prevOutputPath string
}

func (e *Engine) executeStep(ctx context.Context, step StepSpec, pipeTitle, lastOutput string, handoff stepHandoff, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	m := handoff.manifest
	runID, pipelineID, taskID, cwd := m.RunID, m.PipelineID, m.TaskID, domain.ResolveCwd(m.Cwd)
	stepOutTarget := filepath.Join(m.ArtifactsDir, fmt.Sprintf("%02d-%s.md", handoff.stepIndex+1, slugify(step.Name)))
	baseEnv := []string{
		"BRIGHT_PIPELINE_ID=" + pipelineID,
		"BRIGHT_RUN_ID=" + runID,
		"BRIGHT_STEP_ID=" + step.ID,
		"BRIGHT_TASK_ID=" + taskID,
		"BRIGHT_PROJECT_ID=" + m.ProjectID,
		"BRIGHT_ARTIFACTS_DIR=" + m.ArtifactsDir,
		"BRIGHT_MANIFEST=" + handoff.manifestPath,
		"BRIGHT_STEP_OUTPUT=" + stepOutTarget,
	}
	if m.WorktreePath != "" {
		baseEnv = append(baseEnv, "BRIGHT_WORKTREE_PATH="+m.WorktreePath)
	}
	if m.WorktreeID != "" {
		baseEnv = append(baseEnv, "BRIGHT_WORKTREE_ID="+m.WorktreeID)
	}
	if m.Branch != "" {
		baseEnv = append(baseEnv, "BRIGHT_BRANCH="+m.Branch)
	}
	if m.RepoID != "" {
		baseEnv = append(baseEnv, "BRIGHT_REPO_ID="+m.RepoID)
	}
	if e.store != nil {
		if p := e.store.Path(); p != "" && p != ":memory:" {
			baseEnv = append(baseEnv, "BRIGHT_DB="+p)
		}
	}

	switch strings.ToLower(step.Kind) {
	case "shell":
		if err := e.store.MayStart(ctx, domain.ProgramStart{Text: step.Command}); err != nil {
			return "", "", err
		}
		cmd := exec.CommandContext(ctx, "sh", "-c", step.Command)
		if err := domain.CheckCwd(cwd); err != nil {
			return "", "", err
		}
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), baseEnv...)
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		out := strings.TrimSpace(buf.String())
		return out, out, err

	case "gate":
		want := strings.TrimSpace(step.Expect)
		if want == "" || strings.EqualFold(want, "APPROVE") {
			// Interactive approval / QA checklist gate: block serially until approved or cancelled.
			if onProgress != nil {
				onProgress("needs_input", "", "", "Waiting for QA approval — press a (approve) or x (cancel)", step.Prompt)
			}
			select {
			case note := <-advanceCh:
				if strings.TrimSpace(note) == "" {
					return "Approved by reviewer", "Approved by reviewer", nil
				}
				msg := "Approved: " + note
				return msg, msg, nil
			case <-ctx.Done():
				return "Gate cancelled", "Gate cancelled", ctx.Err()
			}
		}
		if !strings.Contains(strings.ToLower(lastOutput), strings.ToLower(want)) {
			return lastOutput, lastOutput, fmt.Errorf("gate failed: expected %q in prior output", want)
		}
		msg := fmt.Sprintf("gate matched %q", want)
		return msg, msg, nil

	case "record", "action", "verb":
		e.mu.Lock()
		inv := e.invoker
		e.mu.Unlock()
		if inv == nil {
			return nil, "", fmt.Errorf("no action invoker wired for record step")
		}
		expandedArgs := cloneScopeArgs(step.Args)
		// Automatically supply runId (and cwd when in a registered worktree) to actions that accept them.
		if _, hasRun := expandedArgs["runId"]; !hasRun && (strings.HasPrefix(step.Action, "pr.") || strings.HasPrefix(step.Action, "worktree.") || strings.HasPrefix(step.Action, "pipeline.")) {
			expandedArgs["runId"] = runID
		}
		if _, hasCwd := expandedArgs["cwd"]; !hasCwd && m.WorktreePath != "" && step.Action == "pr.create" {
			expandedArgs["cwd"] = m.WorktreePath
		}
		res, err := inv(domain.WithOrigin(ctx, "Pipeline"), step.Action, expandedArgs)
		if err != nil {
			return nil, "", err
		}
		return res, stringifyStepData(res), nil

	case "agent":
		harness := step.Harness
		if harness == "" {
			harness = e.store.DefaultHarness(ctx)
		}
		stepToken := newStepToken()
		prompt := step.Prompt
		if m.ProjectID != "" {
			prompt = fmt.Sprintf("Project: %s (`%s`) — run `bright project context --id %s` (or MCP `project.context`) to fetch important saved project context.\n\n%s",
				m.ProjectTitle, m.ProjectID, m.ProjectID, prompt)
		}
		if handoff.stepIndex == 0 && m.WorktreePath == "" {
			prompt += "\n\nGit Worktree Policy: If this pipeline changes code in a git repo, create an isolated git worktree first and register it with bright before you change anything in it:\n" +
				"  bright worktree register --path <worktree-path> --branch <branch>\n" +
				"(auto-reads $BRIGHT_RUN_ID and $BRIGHT_TASK_ID; all downstream stages will run inside that worktree and attach their artifacts to it)."
		}
		if block := FormatHandoffPrompt(handoff.manifest, handoff.manifestPath, handoff.stepIndex); block != "" {
			prompt += "\n\n" + block
		}
		prompt += fmt.Sprintf(
			"\n\nStage identity env vars are set: BRIGHT_RUN_ID=%s BRIGHT_STEP_ID=%s BRIGHT_STEP_TOKEN=%s BRIGHT_ARTIFACTS_DIR=%s (plus BRIGHT_PANE_ID, BRIGHT_TASK_ID, BRIGHT_MANIFEST).\n"+
				"When this stage is complete, report completion + any created file paths via CLI:\n"+
				"  bright pipeline complete_step --summary \"<summary>\" --artifacts \"<path1>,<path2>\"\n"+
				"(or report files mid-stage with `bright pipeline report_artifact --path <file>`).",
			runID, step.ID, stepToken, m.ArtifactsDir,
		)

		if e.mux == nil {
			msg := "agent step queued (headless): " + prompt
			return msg, msg, nil
		}
		env := append(append([]string(nil), baseEnv...), "BRIGHT_STEP_TOKEN="+stepToken)
		var hSpec *mux.HarnessSpec
		if e.store != nil {
			if rec, herr := e.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); herr == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
		}
		initialPrompt := prompt
		if strings.EqualFold(harness, "shell") {
			// Agent stages launched with the interactive shell harness (e.g. manual/test
			// stages) carry a Markdown briefing rather than an executable shell command.
			initialPrompt = ""
		}
		info, err := e.mux.Spawn(mux.SpawnOptions{
			Title:         fmt.Sprintf("%s · %s", pipeTitle, step.Name),
			Harness:       harness,
			HarnessSpec:   hSpec,
			Cwd:           cwd,
			TaskID:        taskID,
			ProjectID:     m.ProjectID,
			InitialPrompt: initialPrompt,
			Env:           env,
		})
		if err != nil {
			return nil, "", err
		}
		paneProps := map[string]any{
			"title":      info.Title,
			"harness":    info.Harness,
			"model":      info.Model,
			"runStatus":  info.Status,
			"command":    info.Command,
			"cwd":        info.Cwd,
			"taskId":     taskID,
			"pipelineId": pipelineID,
			"runId":      runID,
			"stepId":     step.ID,
		}
		if m.WorktreeID != "" {
			paneProps["worktreeId"] = m.WorktreeID
		}
		if m.RepoID != "" {
			paneProps["repoId"] = m.RepoID
		}
		_, _ = e.store.Upsert(ctx, "pane", info.ID, paneProps)
		if taskID != "" {
			_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: info.ID}, "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		if onProgress != nil {
			onProgress("running", info.ID, stepToken, fmt.Sprintf("Running %s in %s — waiting for MCP pipeline.complete_step (v pane · a advance · x cancel)", harness, info.ID), fmt.Sprintf("Spawned %s pane %s (run=%s step=%s)...", harness, info.ID, runID, step.ID))
		}
		out, err := e.waitForAgentStep(ctx, runID, step.ID, info.ID, stepToken, harness, advanceCh, onProgress)
		return out, out, err

	default:
		return nil, "", fmt.Errorf("unknown step kind %q", step.Kind)
	}
}

// outputEvery is how often the output of a waiting step is saved while it changes.
const outputEvery = 3 * time.Second

// waitForAgentStep blocks serially until the spawned agent reports completion via
// MCP/CLI `pipeline.complete_step` (persisted as a verified `step_signal` record in
// SQLite WAL using BRIGHT_RUN_ID, BRIGHT_STEP_ID, BRIGHT_PANE_ID, BRIGHT_STEP_TOKEN),
// exits cleanly, is manually advanced (`a`), or the pipeline run is cancelled (`x`).
func (e *Engine) waitForAgentStep(ctx context.Context, runID, stepID, paneID, stepToken, harness string, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (string, error) {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	lastReport, lastSummary := time.Time{}, ""
	var idleSince time.Time
	sawWorking := false
	signalRef := domain.Ref{Kind: "step_signal", ID: StepSignalID(runID, stepID)}

	// Fast wakeup channel triggered by in-process store events for step_signal.
	sigWake := make(chan struct{}, 1)
	var unsub func()
	if e.store != nil {
		unsub = e.store.Subscribe(func(ev domain.Event) {
			if ev.Ref.Kind == "step_signal" && ev.Ref.ID == signalRef.ID {
				select {
				case sigWake <- struct{}{}:
				default:
				}
			}
		})
		defer unsub()
	}

	checkSignal := func() (done bool, out string, err error) {
		if e.store == nil {
			return false, "", nil
		}
		sig, getErr := e.store.Get(ctx, signalRef)
		if getErr != nil {
			return false, "", nil
		}
		// Verify token & pane identity when present so stale/wrong signals never match.
		if tok := sig.StringProp("token"); tok != "" && stepToken != "" && tok != stepToken {
			return false, "", nil
		}
		if pid := sig.StringProp("paneId"); pid != "" && pid != paneID {
			return false, "", nil
		}
		summary := strings.TrimSpace(sig.StringProp("summary"))
		if summary == "" {
			snap, _ := e.mux.SnapshotText(paneID)
			summary = lastNonEmptyLines(snap, 8)
		}
		if strings.EqualFold(sig.StringProp("status"), "failed") {
			if summary == "" {
				summary = fmt.Sprintf("%s reported step %s failed via MCP", harness, stepID)
			}
			return true, summary, fmt.Errorf("%s failed: %s", stepID, summary)
		}
		if summary == "" {
			summary = fmt.Sprintf("Completed %s (%s) via pipeline.complete_step", harness, paneID)
		}
		return true, summary, nil
	}

	for {
		select {
		case <-ctx.Done():
			if !left(ctx) {
				_ = e.mux.Stop(paneID)
			}
			return fmt.Sprintf("Cancelled %s pane %s", harness, paneID), ctx.Err()

		case note := <-advanceCh:
			snap, _ := e.mux.SnapshotText(paneID)
			tail := lastNonEmptyLines(snap, 8)
			if strings.TrimSpace(note) != "" {
				return note + "\n" + tail, nil
			}
			if tail == "" {
				return fmt.Sprintf("Completed %s (%s) — advanced", harness, paneID), nil
			}
			return tail, nil

		case <-sigWake:
			if done, out, err := checkSignal(); done {
				return out, err
			}

		case <-ticker.C:
			// 1. Primary deterministic completion path: cross-process SQLite WAL `step_signal`
			// written by MCP `pipeline.complete_step` or `bright pipeline complete_step`.
			if done, out, err := checkSignal(); done {
				return out, err
			}

			info, ok := e.mux.Get(paneID)
			if !ok {
				return fmt.Sprintf("Pane %s closed", paneID), nil
			}
			snap, _ := e.mux.SnapshotText(paneID)
			tail := lastNonEmptyLines(snap, 6)

			if !info.Alive {
				if info.ExitCode != 0 {
					return tail, fmt.Errorf("%s pane %s exited with code %d", harness, paneID, info.ExitCode)
				}
				if tail == "" {
					tail = fmt.Sprintf("%s pane %s completed (exit 0)", harness, paneID)
				}
				return tail, nil
			}

			if info.Status == "running" {
				sawWorking = true
				idleSince = time.Time{}
			} else if info.Status == "idle" && sawWorking && idleSince.IsZero() {
				idleSince = time.Now()
			}

			if onProgress != nil {
				summary := fmt.Sprintf("Running %s in %s — awaiting pipeline.complete_step (v pane · a advance · x cancel)", harness, paneID)
				stepSt := "running"
				if info.Status == "needs_input" {
					stepSt = "needs_input"
					summary = fmt.Sprintf("%s (%s) waiting for input — press v to open pane", harness, paneID)
				} else if !idleSince.IsZero() && time.Since(idleSince) >= 10*time.Second {
					stepSt = "needs_input"
					summary = fmt.Sprintf("%s (%s) is idle — press a to advance or v to inspect", harness, paneID)
				}
				// Each summary goes with one status, so a new status is reported at once.
				if summary == lastSummary && time.Since(lastReport) < outputEvery {
					continue
				}
				lastReport, lastSummary = time.Now(), summary
				outText := tail
				if outText == "" {
					outText = fmt.Sprintf("Running %s in %s...", harness, paneID)
				}
				onProgress(stepSt, paneID, stepToken, summary, outText)
			}
		}
	}
}

func hasStandaloneMarker(text, marker string) bool {
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.Contains(t, "When this stage is complete") || strings.Contains(t, "print "+marker) {
			continue
		}
		cleaned := strings.TrimLeft(t, "•-*>` \t")
		if cleaned == marker || strings.HasPrefix(cleaned, marker) {
			return true
		}
	}
	return false
}

func lastNonEmptyLines(text string, maxLines int) string {
	raw := strings.Split(text, "\n")
	var kept []string
	for _, l := range raw {
		t := strings.TrimSpace(l)
		if t != "" {
			kept = append(kept, t)
		}
	}
	if len(kept) > maxLines {
		kept = kept[len(kept)-maxLines:]
	}
	return strings.Join(kept, "\n")
}

// persistRun writes how a run is doing. Bright writes that by itself, so u steps over it.
func (e *Engine) persistRun(ctx context.Context, ref domain.Ref, status, curStep, summary string, logs []StepResult) {
	_, _ = e.store.Patch(store.Automatic(ctx), ref, map[string]any{
		"status":      status,
		"currentStep": curStep,
		"summary":     summary,
		"stepLogs":    logs,
	})
}

func firstStepName(steps []StepSpec) string {
	if len(steps) == 0 {
		return ""
	}
	return steps[0].Name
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
