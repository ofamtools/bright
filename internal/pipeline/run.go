package pipeline

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/steptime"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-agentkit/recover"
)

// execute runs the steps and answers when the run has ended.
func (e *Engine) execute(ctx context.Context, p *preparedRun) (domain.Record, error) {
	defer e.leave(p)
	if err := e.waitForTurn(ctx, p); err != nil {
		return e.neverBegan(ctx, p, err)
	}
	pipeRec, runRec, steps, logs := p.pipe, p.run, p.steps, p.logs
	pipelineID, taskID, taskTitle, cwd := pipeRec.ID, p.taskID, p.taskTitle, p.cwd
	runCtx, advanceCh := p.runContext, p.advance
	e.mu.Lock()
	wtCreator := e.worktreeCreator
	gitRunner := e.gitRunner
	stepPassed := e.stepPassed
	e.mu.Unlock()

	// Automatic git worktree isolation when enabled and not already running inside a worktree.
	wtOutcome := prepareAutoWorktree(ctx, e.store, pipeRec, runRec, taskID, taskTitle, cwd, wtCreator)
	if wtOutcome.Created && wtOutcome.WorktreePath != "" {
		cwd = wtOutcome.WorktreePath
		if refreshed, rerr := e.store.Get(ctx, runRec.Ref()); rerr == nil {
			runRec = refreshed
		}
	}

	allDone := fmt.Sprintf("Completed all %d steps.", len(steps))
	if began := wtOutcome.Began; began.Says != "" && len(logs) > 0 {
		logs[0].AttemptLog = append(logs[0].AttemptLog, began.Says)
		if began.Doubt {
			allDone += " " + began.Says
		}
	}

	artifactsDir := RunArtifactsDir(e.store, runRec.ID)
	manifest := RunManifest{
		RunID:        runRec.ID,
		PipelineID:   pipelineID,
		TaskID:       taskID,
		TaskTitle:    taskTitle,
		ProjectID:    p.projID,
		ProjectTitle: p.projTitle,
		Task:         p.task,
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
	if p.goesOn != nil {
		stepsOfManifest(ctx, e.store, runRec.StringProp("goesOnFrom"), &manifest)
	}
	manifestPath := WriteManifest(artifactsDir, manifest)
	_, _ = e.store.Patch(store.Automatic(ctx), runRec.Ref(), map[string]any{
		"artifactsDir": artifactsDir,
		"manifestPath": manifestPath,
	})

	prevOutputPath := ""
	finalStatus := "passed"
	finalSummary := allDone

	guard, preflightErr := newContractGuard(ctx, e.store, asLocked(pipeRec, runRec), runRec, cwd, steps, gitRunner)
	seqScope := Scope{
		Args: map[string]any{
			"pipelineId": pipelineID,
			"taskId":     taskID,
			"runId":      runRec.ID,
			"cwd":        cwd,
		},
		Task:    p.task,
		Record:  pipeRec,
		Values:  p.values,
		Results: gaveNothing(steps),
	}
	memory := readMemory(runRec)
	var first stepNext
	if p.goesOn != nil {
		first, prevOutputPath = p.goesOn.begins(), p.goesOn.scope(&seqScope)
	} else {
		first = e.nextStep(ctx, stepEnd{runID: runRec.ID, steps: steps, at: -1, memory: memory, logs: logs, manifest: &manifest})
	}
	savesSoFar := domain.ReadPipelineFields(pipeRec).AfterRestart == domain.RestartAgain
	e.saveMemory(ctx, p, memory)
	reasonFor, reason, sent := first.to, first.reason, first.back
	ends := func(status, summary string) { // noted at once, the record can take its time
		e.noteEnd(runRec.ID, runEnd{Status: status, Summary: summary, Logs: logs})
	}
	var seqErr error
	if preflightErr != nil {
		finalStatus = "failed"
		finalSummary = preflightErr.Error()
	} else {
		for startIdx := first.to; startIdx < len(steps); {
			loopNextIdx := -1
			loopLastOutput := ""
			var stepWait time.Duration
			var segRes SequenceResult
			segRes, seqErr = RunSequence(runCtx, steps[startIdx:], SequenceOptions{
				CallerID: "pipeline:" + pipelineID,
				Scope:    seqScope,
				BeforeStep: func(stepCtx context.Context, localIdx int, step StepSpec, sc *Scope) {
					i := startIdx + localIdx
					stepWait = 0
					if p.goesOn == nil { // a step that is still at work does not wait
						if err := e.waitIfPaused(stepCtx, runRec.Ref(), step.Name, logs); err != nil {
							return
						}
					}
					manifest = refreshManifest(ctx, e.store, manifest, cwd)
					manifest.Steps[i].Status = "running"
					manifestPath = WriteManifest(artifactsDir, manifest)

					if p.goesOn == nil {
						logs[i].StartedAt, logs[i].EndedAt = time.Now().UTC(), time.Time{}
						logs[i].Attempts++
					}
					logs[i].Status = "running"
					e.persistRun(ctx, runRec.Ref(), "running", step.Name, "Executing "+step.Name, logs)

					if manifest.Task != nil {
						sc.Task = manifest.Task
					}
					sc.Legacy = pipelineLegacyVars(manifest, pipeRec.Title(), sc.LastOutput, manifestPath, prevOutputPath)
				},
				ExecStep: func(stepCtx context.Context, localIdx int, expanded StepSpec, sc Scope) (any, string, error) {
					i := startIdx + localIdx
					stepCwd := domain.ResolveCwd(manifest.Cwd)
					var stepLocked []string
					var stepSHA string
					var err error
					if work := p.goesOn; work != nil {
						p.goesOn = nil
						stepCtx = context.WithValue(stepCtx, goesOnKey{}, work)
						work.bringAlong(stepCtx, e.store, runRec.ID)
						stepLocked, stepSHA, err = guard.goesOn(stepCtx, stepCwd, expanded, work)
					} else if stepLocked, stepSHA, err = guard.preStep(stepCtx, stepCwd, expanded); err == nil && savesSoFar {
						now := soFar{Step: expanded.ID, Token: logs[i].Token, Locked: stepSHA, Gave: sc.Results, Last: sc.Last, LastOutput: sc.LastOutput, OutputPath: prevOutputPath}
						if i == reasonFor {
							now.Reason = reason
						}
						err = now.save(artifactsDir)
					}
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
						waited:         &stepWait,
					}
					if i == reasonFor {
						handoff.reason, handoff.sent = reason, sent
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
					p.goesOn = nil // also when the step could not even begin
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
						defer RegisterArtifacts(ctx, e.store, runRec.ID, manifest.TaskID, logs[i].PaneID, step.ID, []string{outFile})
					}
					manifest.Steps[i].Summary = truncate(strings.TrimSpace(outcome.Output), 500)
					manifest = refreshManifest(ctx, e.store, manifest, cwd)

					if runCtx.Err() != nil {
						logs[i].Status = "cancelled"
						logs[i].AttemptLog = append(logs[i].AttemptLog, fmt.Sprintf("attempt %d: cancelled", logs[i].Attempts))
						recordAttempt(&logs[i], "cancelled", stepWait, runCtx.Err(), "cancelled")
						manifest.Steps[i].Status = "cancelled"
						WriteManifest(artifactsDir, manifest)
						finalStatus = "cancelled"
						finalSummary = "Cancelled during " + step.Name
						if stays, ok := outcome.Data.(paneStays); ok {
							finalSummary += ". " + stays.words()
						}
						ends(finalStatus, finalSummary)
						e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
						return
					}
					next := e.nextStep(ctx, stepEnd{runID: runRec.ID, steps: steps, at: i, data: outcome.Data, output: outcome.Output, err: stepErr, memory: memory, logs: logs, manifest: &manifest})
					e.saveMemory(ctx, p, memory)
					reasonFor, reason, sent = next.to, next.reason, next.back
					if next.back {
						attStatus := "passed"
						if stepErr != nil || next.answer == saidFailed {
							attStatus = "failed"
						}
						if stepErr != nil {
							logs[i].FailureClass = recover.Classify(outcome.Output, stepErr)
						}
						recordAttempt(&logs[i], attStatus, stepWait, stepErr, next.say)
						WriteManifest(artifactsDir, manifest)
						loopNextIdx = next.to
						loopLastOutput = outcome.Output
						e.persistRun(ctx, runRec.Ref(), "running", steps[next.to].Name, next.say, logs)
						return
					}
					if next.to < 0 {
						logs[i].Status, logs[i].FailureClass = "failed", recover.Classify(outcome.Output, next.why)
						manifest.Steps[i].Status = "failed"
						WriteManifest(artifactsDir, manifest)
						if logs[i].Output == "" {
							logs[i].Output = next.why.Error()
						}
						finalStatus = "failed"
						finalSummary = fmt.Sprintf("Failed at %s: %v", step.Name, next.why)
						recordAttempt(&logs[i], "failed", stepWait, next.why, finalSummary)
						ends(finalStatus, finalSummary)
						e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
						return
					}
					if next.to != i+1 || stepErr != nil { // a step that failed goes on only like that
						loopNextIdx = next.to
					}
					logs[i].Status, logs[i].FailureClass = "passed", ""
					if stepErr != nil || next.answer == saidFailed {
						summary := "failed"
						if next.to < len(steps) && next.to != i+1 {
							summary = "failed -> " + steps[next.to].ID
						}
						logs[i].AttemptLog = append(logs[i].AttemptLog, fmt.Sprintf("attempt %d: %s", logs[i].Attempts, summary))
						recordAttempt(&logs[i], "failed", stepWait, stepErr, summary)
					} else {
						logs[i].AttemptLog = append(logs[i].AttemptLog, fmt.Sprintf("attempt %d: passed", logs[i].Attempts))
						recordAttempt(&logs[i], "passed", stepWait, nil, cmp.Or(next.answer, "passed"))
						if stepPassed != nil {
							stepPassed(ctx, runRec.ID, steps, i, outcome.Output)
						}
					}
					manifest.Steps[i].Status = "passed"
					WriteManifest(artifactsDir, manifest)
					if next.to >= len(steps) {
						ends(finalStatus, finalSummary)
					}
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
				finalSummary = allDone
				seqErr = nil
				continue
			}
			break
		}
	}
	if left(runCtx) {
		return runRec, ErrStopped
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

	updatedRun, err := e.saveEnd(ctx, runRec.Ref(), runEnd{Status: finalStatus, Summary: finalSummary, Logs: logs})
	if err != nil {
		return runRec, err
	}
	e.afterEnd(ctx, updatedRun)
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

type stepHandoff struct {
	stepIndex      int
	manifest       RunManifest
	manifestPath   string
	prevOutputPath string
	reason         string         // why the work came back to this step
	sent           bool           // it came back, so an answer from before does not do
	waited         *time.Duration // optional sink for lock/gate wait time
}

func recordAttempt(log *StepResult, status string, waited time.Duration, err error, summary string) {
	var total time.Duration
	if !log.StartedAt.IsZero() && !log.EndedAt.IsZero() {
		total = max(0, log.EndedAt.Sub(log.StartedAt))
	}
	waitMs, workMs := steptime.Split(log.Output, total, waited)
	errText := ""
	if err != nil {
		errText = truncate(strings.TrimSpace(err.Error()), 300)
	}
	log.History = append(log.History, StepAttempt{
		Attempt:   max(1, log.Attempts),
		StartedAt: log.StartedAt,
		EndedAt:   log.EndedAt,
		Status:    status,
		WaitMs:    waitMs,
		WorkMs:    workMs,
		Error:     errText,
		Summary:   truncate(strings.TrimSpace(summary), 200),
	})
}

func (e *Engine) executeStep(ctx context.Context, step StepSpec, pipeTitle, lastOutput string, handoff stepHandoff, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	m := handoff.manifest
	if goesOn(ctx) == nil {
		if data, out, ok := e.remembered(ctx, step, m, handoff.sent); ok {
			return data, out, nil
		}
	}
	runID, pipelineID, taskID, cwd := m.RunID, m.PipelineID, m.TaskID, domain.ResolveCwd(m.Cwd)
	stepOutTarget := filepath.Join(m.ArtifactsDir, fmt.Sprintf("%02d-%s.md", handoff.stepIndex+1, slugify(step.Name)))
	baseEnv := []string{}
	for _, pair := range [][2]string{
		{"PIPELINE_ID", pipelineID},
		{"RUN_ID", runID},
		{"STEP_ID", step.ID},
		{"TASK_ID", taskID},
		{"PROJECT_ID", m.ProjectID},
		{"ARTIFACTS_DIR", m.ArtifactsDir},
		{"MANIFEST", handoff.manifestPath},
		{"STEP_OUTPUT", stepOutTarget},
	} {
		baseEnv = append(baseEnv, domain.DualEnv(pair[0], pair[1])...)
	}
	if m.WorktreePath != "" {
		baseEnv = append(baseEnv, domain.DualEnv("WORKTREE_PATH", m.WorktreePath)...)
	}
	if m.WorktreeID != "" {
		baseEnv = append(baseEnv, domain.DualEnv("WORKTREE_ID", m.WorktreeID)...)
	}
	if m.Branch != "" {
		baseEnv = append(baseEnv, domain.DualEnv("BRANCH", m.Branch)...)
	}
	if m.RepoID != "" {
		baseEnv = append(baseEnv, domain.DualEnv("REPO_ID", m.RepoID)...)
	}
	if e.store != nil {
		if p := e.store.Path(); p != "" && p != ":memory:" {
			baseEnv = append(baseEnv, domain.DualEnv("DB", p)...)
		}
	}

	switch strings.ToLower(step.Kind) {
	case "shell":
		return e.shellStep(ctx, step, cwd, baseEnv, handoff.waited, onProgress)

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

// persistRun writes how a run is doing. Mabuchii writes that by itself, so u steps over it.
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
