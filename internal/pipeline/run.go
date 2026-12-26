package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// Run executes a pipeline synchronously (for CLI/MCP/tests) and persists live `run` state.
func (e *Engine) Run(ctx context.Context, pipelineID string) (domain.Record, error) {
	return e.RunForTask(ctx, pipelineID, "")
}

// RunForTask executes a reusable pipeline template against a specific task (optional).
// When taskID is supplied, the task's title, cwd, notes, and subtask tree are bound to the run.
func (e *Engine) RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error) {
	return e.Start(ctx, RunRequest{PipelineID: pipelineID, TaskID: taskID})
}

// Start runs a pipeline with values that its steps can read as {{name}}.
func (e *Engine) Start(ctx context.Context, req RunRequest) (domain.Record, error) {
	if req.NoWait || req.RunID != "" {
		return domain.Record{}, domain.NotBuilt("a start that does not wait, or with an ID of its own")
	}
	pipelineID, taskID := req.PipelineID, req.TaskID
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
	if err := cmp.Or(answersNotBuilt(steps), runsNotBuilt(pipeRec)); err != nil {
		return domain.Record{}, err
	}
	values, err := plainValues(req.Values)
	if err != nil {
		return domain.Record{}, err
	}
	if err := missingValue(steps, values); err != nil {
		return domain.Record{}, err
	}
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
	if len(values) > 0 {
		runProps["values"] = values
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
		Task:    taskSnap,
		Record:  pipeRec,
		Values:  values,
		Results: gaveNothing(steps),
	}
	memory := &stepMemory{}
	first := e.nextStep(ctx, stepEnd{runID: runRec.ID, steps: steps, at: -1, memory: memory, logs: logs, manifest: &manifest})
	reasonFor, reason := first.to, first.reason
	var seqErr error
	if preflightErr != nil {
		finalStatus = "failed"
		finalSummary = preflightErr.Error()
	} else {
		for startIdx := first.to; startIdx < len(steps); {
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
					if i == reasonFor {
						handoff.reason = reason
					}
					data, out, err := e.executeStep(stepCtx, expanded, pipeRec.Title(), sc.LastOutput, handoff, advanceCh, onProgress)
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
					seqScope.Results[step.ID] = &StepGave{Data: outcome.Data, Output: outcome.Output}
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
					next := e.nextStep(ctx, stepEnd{runID: runRec.ID, steps: steps, at: i, data: outcome.Data, output: outcome.Output, err: stepErr, memory: memory, logs: logs, manifest: &manifest})
					reasonFor, reason = next.to, next.reason
					if next.back {
						WriteManifest(artifactsDir, manifest)
						loopNextIdx = next.to
						loopLastOutput = outcome.Output
						e.persistRun(ctx, runRec.Ref(), "running", steps[next.to].Name, next.say, logs)
						return
					}
					if next.to < 0 {
						logs[i].Status = "failed"
						manifest.Steps[i].Status = "failed"
						WriteManifest(artifactsDir, manifest)
						if logs[i].Output == "" {
							logs[i].Output = next.why.Error()
						}
						finalStatus = "failed"
						finalSummary = fmt.Sprintf("Failed at %s: %v", step.Name, next.why)
						e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
						return
					}
					if next.to != i+1 {
						loopNextIdx = next.to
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
				StopAfter: func(int) bool { return loopNextIdx >= 0 || finalStatus != "passed" },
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

type stepHandoff struct {
	stepIndex      int
	manifest       RunManifest
	manifestPath   string
	prevOutputPath string
	reason         string // why the work came back to this step
}

func (e *Engine) executeStep(ctx context.Context, step StepSpec, pipeTitle, lastOutput string, handoff stepHandoff, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	m := handoff.manifest
	if out, ok := e.remembered(ctx, step, m); ok {
		return out, out, nil
	}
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
		return e.shellStep(ctx, step, cwd, baseEnv, onProgress)

	case "gate":
		return e.gateStep(ctx, step, lastOutput, advanceCh, onProgress)

	case "record", "action", "verb":
		return e.recordStep(ctx, step, m)

	case "agent":
		return e.agentStep(ctx, step, pipeTitle, handoff, baseEnv, advanceCh, onProgress)

	default:
		return nil, "", fmt.Errorf("unknown step kind %q", step.Kind)
	}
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
