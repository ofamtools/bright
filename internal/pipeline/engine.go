package pipeline

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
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
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Kind    string         `json:"kind"` // shell, gate, record, agent
	Command string         `json:"command,omitempty"`
	Expect  string         `json:"expect,omitempty"`
	Harness string         `json:"harness,omitempty"`
	Prompt  string         `json:"prompt,omitempty"`
	Action  string         `json:"action,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
}

// StepResult captures the outcome of a single executed step.
type StepResult struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"` // pending, running, needs_input, passed, failed, cancelled
	Output     string `json:"output"`
	PaneID     string `json:"paneId,omitempty"`
	Token      string `json:"token,omitempty"`
	DurationMs int64  `json:"durationMs"`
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
	mu        sync.Mutex
	store     *store.Store
	mux       mux.Backend
	invoker   ActionInvoker
	cancels   map[string]context.CancelFunc
	advancers map[string]chan string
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
		cancels:   make(map[string]context.CancelFunc),
		advancers: make(map[string]chan string),
	}
}

// SetInvoker sets or updates the catalog action invoker used by `record` steps.
func (e *Engine) SetInvoker(inv ActionInvoker) {
	e.mu.Lock()
	e.invoker = inv
	e.mu.Unlock()
}

// Run executes a pipeline synchronously (for CLI/MCP/tests) and persists live `run` state.
func (e *Engine) Run(ctx context.Context, pipelineID string) (domain.Record, error) {
	return e.RunForTask(ctx, pipelineID, "")
}

// RunForTask executes a reusable pipeline template against a specific task (optional).
// When taskID is supplied, the task's title, cwd, notes, and subtask tree are bound to the run.
func (e *Engine) RunForTask(ctx context.Context, pipelineID, taskID string) (domain.Record, error) {
	pipeRec, err := e.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipelineID})
	if err != nil {
		return domain.Record{}, fmt.Errorf("load pipeline %s: %w", pipelineID, err)
	}
	steps := LoadSteps(ctx, e.store, pipeRec)
	if taskID == "" {
		taskID = pipeRec.StringProp("taskId")
	}
	cwd := pipeRec.StringProp("cwd")
	taskTitle := ""
	if taskID != "" {
		if tRec, err := e.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskTitle = tRec.Title()
			if tc := tRec.StringProp("cwd"); tc != "" {
				cwd = tc
			}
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
	_, _ = e.store.Patch(ctx, pipeRec.Ref(), map[string]any{
		"status":    "running",
		"lastRunId": runRec.ID,
	})
	_, _ = e.store.Relate(ctx, runRec.Ref(), "executes", pipeRec.Ref(), nil)
	if taskID != "" {
		_, _ = e.store.Relate(ctx, runRec.Ref(), "tracks", domain.Ref{Kind: "task", ID: taskID}, nil)
	}

	runCtx, cancel := context.WithCancel(ctx)
	advanceCh := make(chan string, 1)
	e.mu.Lock()
	e.cancels[runRec.ID] = cancel
	e.advancers[runRec.ID] = advanceCh
	e.mu.Unlock()
	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.cancels, runRec.ID)
		delete(e.advancers, runRec.ID)
		e.mu.Unlock()
	}()

	artifactsDir := RunArtifactsDir(e.store, runRec.ID)
	manifest := RunManifest{
		RunID:        runRec.ID,
		PipelineID:   pipelineID,
		TaskID:       taskID,
		TaskTitle:    taskTitle,
		Cwd:          cwd,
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
	_, _ = e.store.Patch(ctx, runRec.Ref(), map[string]any{
		"artifactsDir": artifactsDir,
		"manifestPath": manifestPath,
	})

	lastOutput := ""
	prevOutputPath := ""
	finalStatus := "passed"
	finalSummary := fmt.Sprintf("Completed all %d steps.", len(steps))

	for i, step := range steps {
		if runCtx.Err() != nil {
			finalStatus = "cancelled"
			finalSummary = "Cancelled before " + step.Name
			break
		}
		// Reload live run state so worktree/repo/artifacts registered by earlier stages
		// automatically propagate into this stage's cwd, env vars, and handoff block!
		effectiveCwd := cwd
		var wtID, wtPath, branch, repoID string
		var knownArtifacts []string
		if freshRun, ferr := e.store.Get(ctx, runRec.Ref()); ferr == nil {
			wtID = freshRun.StringProp("worktreeId")
			wtPath = freshRun.StringProp("worktreePath")
			branch = freshRun.StringProp("branch")
			repoID = freshRun.StringProp("repoId")
			if wtPath != "" {
				effectiveCwd = wtPath
			}
			knownArtifacts = ParseArtifactPaths(freshRun.Props["artifacts"])
		}
		manifest.RepoID = repoID
		manifest.WorktreeID = wtID
		manifest.WorktreePath = wtPath
		manifest.Branch = branch
		manifest.AllArtifacts = knownArtifacts
		manifestPath = WriteManifest(artifactsDir, manifest)

		started := time.Now()
		logs[i].Status = "running"
		manifest.Steps[i].Status = "running"
		e.persistRun(ctx, runRec.Ref(), "running", step.Name, "Executing "+step.Name, logs)

		onProgress := func(stepStatus, paneID, token, summary, output string) {
			if stepStatus != "" {
				logs[i].Status = stepStatus
			}
			if paneID != "" {
				logs[i].PaneID = paneID
			}
			if token != "" {
				logs[i].Token = token
			}
			logs[i].DurationMs = time.Since(started).Milliseconds()
			if output != "" {
				logs[i].Output = truncate(output, 2000)
			}
			runSt := "running"
			if stepStatus == "needs_input" {
				runSt = "needs_input"
			}
			e.persistRun(ctx, runRec.Ref(), runSt, step.Name, summary, logs)
		}

		handoff := stepHandoff{
			stepIndex:      i,
			artifactsDir:   artifactsDir,
			manifestPath:   manifestPath,
			prevOutputPath: prevOutputPath,
			worktreeID:     wtID,
			worktreePath:   wtPath,
			branch:         branch,
			repoID:         repoID,
			priorSteps:     manifest.Steps[:i],
			allArtifacts:   knownArtifacts,
		}

		out, stepErr := e.executeStep(runCtx, pipelineID, runRec.ID, step, effectiveCwd, taskID, taskTitle, pipeRec.Title(), lastOutput, handoff, advanceCh, onProgress)
		logs[i].DurationMs = time.Since(started).Milliseconds()
		logs[i].Output = truncate(out, 2000)

		// Persist step output to disk and collect any newly reported artifacts!
		outFile := WriteStepOutput(artifactsDir, i, step.ID, step.Name, out)
		manifest.Steps[i].OutputPath = outFile
		if sig, serr := e.store.Get(ctx, domain.Ref{Kind: "step_signal", ID: StepSignalID(runRec.ID, step.ID)}); serr == nil {
			sigArts := ParseArtifactPaths(sig.Props["artifacts"])
			if len(sigArts) > 0 {
				manifest.Steps[i].Artifacts = sigArts
			}
		}
		if outFile != "" {
			_ = RegisterArtifacts(ctx, e.store, runRec.ID, taskID, logs[i].PaneID, step.ID, []string{outFile})
		}
		if freshRun, ferr := e.store.Get(ctx, runRec.Ref()); ferr == nil {
			manifest.RepoID = freshRun.StringProp("repoId")
			manifest.WorktreeID = freshRun.StringProp("worktreeId")
			manifest.WorktreePath = freshRun.StringProp("worktreePath")
			manifest.Branch = freshRun.StringProp("branch")
			manifest.AllArtifacts = ParseArtifactPaths(freshRun.Props["artifacts"])
		}

		if runCtx.Err() != nil {
			logs[i].Status = "cancelled"
			manifest.Steps[i].Status = "cancelled"
			WriteManifest(artifactsDir, manifest)
			finalStatus = "cancelled"
			finalSummary = "Cancelled during " + step.Name
			e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
			break
		}
		if stepErr != nil {
			logs[i].Status = "failed"
			manifest.Steps[i].Status = "failed"
			WriteManifest(artifactsDir, manifest)
			if logs[i].Output == "" {
				logs[i].Output = stepErr.Error()
			}
			finalStatus = "failed"
			finalSummary = fmt.Sprintf("Failed at %s: %v", step.Name, stepErr)
			e.persistRun(ctx, runRec.Ref(), finalStatus, step.Name, finalSummary, logs)
			break
		}
		logs[i].Status = "passed"
		manifest.Steps[i].Status = "passed"
		WriteManifest(artifactsDir, manifest)
		lastOutput = out
		prevOutputPath = outFile
		e.persistRun(ctx, runRec.Ref(), "running", step.Name, "Passed "+step.Name, logs)
	}

	updatedRun, err := e.store.Patch(ctx, runRec.Ref(), map[string]any{
		"status":      finalStatus,
		"currentStep": "",
		"summary":     finalSummary,
		"stepLogs":    logs,
	})
	_, _ = e.store.Patch(ctx, pipeRec.Ref(), map[string]any{
		"status":    finalStatus,
		"lastRunId": runRec.ID,
	})
	// Schedule delayed safe auto-cleanup of registered worktree when the run passes!
	if finalStatus == "passed" {
		if wtID := updatedRun.StringProp("worktreeId"); wtID != "" {
			delay := e.worktreeCleanupDelay(ctx)
			if delay > 0 {
				ScheduleWorktreeCleanup(e.store, wtID, delay)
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

// Cancel aborts an in-flight pipeline run by run ID.
func (e *Engine) Cancel(runID string) bool {
	e.mu.Lock()
	cancel, ok := e.cancels[runID]
	e.mu.Unlock()
	if ok {
		cancel()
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
	artifactsDir   string
	manifestPath   string
	prevOutputPath string
	worktreeID     string
	worktreePath   string
	branch         string
	repoID         string
	priorSteps     []StepArtifactEntry
	allArtifacts   []string
}

func (e *Engine) executeStep(ctx context.Context, pipelineID, runID string, step StepSpec, cwd, taskID, taskTitle, pipeTitle, lastOutput string, handoff stepHandoff, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (string, error) {
	expandText := func(s string) string {
		s = strings.ReplaceAll(s, "{{lastOutput}}", lastOutput)
		s = strings.ReplaceAll(s, "{{taskId}}", taskID)
		s = strings.ReplaceAll(s, "{{taskTitle}}", taskTitle)
		s = strings.ReplaceAll(s, "{{pipelineTitle}}", pipeTitle)
		s = strings.ReplaceAll(s, "{{artifactsDir}}", handoff.artifactsDir)
		s = strings.ReplaceAll(s, "{{manifestPath}}", handoff.manifestPath)
		s = strings.ReplaceAll(s, "{{prevOutputPath}}", handoff.prevOutputPath)
		s = strings.ReplaceAll(s, "{{artifactPaths}}", strings.Join(handoff.allArtifacts, "\n"))
		s = strings.ReplaceAll(s, "{{worktreePath}}", handoff.worktreePath)
		s = strings.ReplaceAll(s, "{{branch}}", handoff.branch)
		return s
	}
	stepOutTarget := filepath.Join(handoff.artifactsDir, fmt.Sprintf("%02d-%s.md", handoff.stepIndex+1, slugify(step.Name)))
	baseEnv := []string{
		"BRIGHT_PIPELINE_ID=" + pipelineID,
		"BRIGHT_RUN_ID=" + runID,
		"BRIGHT_STEP_ID=" + step.ID,
		"BRIGHT_TASK_ID=" + taskID,
		"BRIGHT_ARTIFACTS_DIR=" + handoff.artifactsDir,
		"BRIGHT_MANIFEST=" + handoff.manifestPath,
		"BRIGHT_STEP_OUTPUT=" + stepOutTarget,
	}
	if handoff.worktreePath != "" {
		baseEnv = append(baseEnv, "BRIGHT_WORKTREE_PATH="+handoff.worktreePath)
	}
	if handoff.worktreeID != "" {
		baseEnv = append(baseEnv, "BRIGHT_WORKTREE_ID="+handoff.worktreeID)
	}
	if handoff.branch != "" {
		baseEnv = append(baseEnv, "BRIGHT_BRANCH="+handoff.branch)
	}
	if handoff.repoID != "" {
		baseEnv = append(baseEnv, "BRIGHT_REPO_ID="+handoff.repoID)
	}
	if e.store != nil {
		if p := e.store.Path(); p != "" && p != ":memory:" {
			baseEnv = append(baseEnv, "BRIGHT_DB="+p)
		}
	}

	switch strings.ToLower(step.Kind) {
	case "shell":
		cmd := exec.CommandContext(ctx, "sh", "-c", expandText(step.Command))
		if cwd != "" {
			cmd.Dir = cwd
		}
		cmd.Env = append(os.Environ(), baseEnv...)
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		return strings.TrimSpace(buf.String()), err

	case "gate":
		want := strings.TrimSpace(step.Expect)
		if want == "" || strings.EqualFold(want, "APPROVE") {
			// Interactive approval / QA checklist gate: block serially until approved or cancelled.
			if onProgress != nil {
				onProgress("needs_input", "", "", "Waiting for QA approval — press a (approve) or x (cancel)", expandText(step.Prompt))
			}
			select {
			case note := <-advanceCh:
				if strings.TrimSpace(note) == "" {
					return "Approved by reviewer", nil
				}
				return "Approved: " + note, nil
			case <-ctx.Done():
				return "Gate cancelled", ctx.Err()
			}
		}
		if !strings.Contains(strings.ToLower(lastOutput), strings.ToLower(want)) {
			return lastOutput, fmt.Errorf("gate failed: expected %q in prior output", want)
		}
		return fmt.Sprintf("gate matched %q", want), nil

	case "record":
		e.mu.Lock()
		inv := e.invoker
		e.mu.Unlock()
		if inv == nil {
			return "", fmt.Errorf("no action invoker wired for record step")
		}
		expandedArgs := make(map[string]any, len(step.Args)+2)
		for k, v := range step.Args {
			if sv, ok := v.(string); ok {
				expandedArgs[k] = expandText(sv)
			} else {
				expandedArgs[k] = v
			}
		}
		// Automatically supply runId (and cwd when in a registered worktree) to actions that accept them.
		if _, hasRun := expandedArgs["runId"]; !hasRun && (strings.HasPrefix(step.Action, "pr.") || strings.HasPrefix(step.Action, "worktree.") || strings.HasPrefix(step.Action, "pipeline.")) {
			expandedArgs["runId"] = runID
		}
		if _, hasCwd := expandedArgs["cwd"]; !hasCwd && handoff.worktreePath != "" && step.Action == "pr.create" {
			expandedArgs["cwd"] = handoff.worktreePath
		}
		res, err := inv(ctx, step.Action, expandedArgs)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(res)
		return string(b), nil

	case "agent":
		harness := step.Harness
		if harness == "" {
			harness = e.store.DefaultHarness(ctx)
		}
		stepToken := newStepToken()
		prompt := expandText(step.Prompt)
		if taskID != "" && e.store != nil {
			if tree, err := e.store.TaskTree(ctx, taskID); err == nil && len(tree) > 0 {
				prompt += "\n\n" + store.FormatTaskTreePrompt(tree)
			}
		}
		if handoff.stepIndex == 0 && handoff.worktreePath == "" {
			prompt += "\n\nGit Worktree Policy: If this pipeline changes code in a git repo, create an isolated git worktree first and register it with bright:\n" +
				"  bright worktree register --path <worktree-path> --branch <branch>\n" +
				"(auto-reads $BRIGHT_RUN_ID and $BRIGHT_TASK_ID; all downstream stages will run inside that worktree and attach their artifacts to it)."
		}
		if handoff.worktreePath != "" || len(handoff.allArtifacts) > 0 || handoff.manifestPath != "" {
			var hb strings.Builder
			hb.WriteString("\n\nPrior Stage Handoff & Disk Artifacts:")
			if handoff.worktreePath != "" {
				hb.WriteString(fmt.Sprintf("\n- Active worktree: %s (branch: %s)", handoff.worktreePath, handoff.branch))
			}
			if handoff.manifestPath != "" {
				hb.WriteString(fmt.Sprintf("\n- Run manifest: %s", handoff.manifestPath))
			}
			if handoff.artifactsDir != "" {
				hb.WriteString(fmt.Sprintf("\n- Save new artifacts in: %s", handoff.artifactsDir))
			}
			for _, p := range handoff.allArtifacts {
				hb.WriteString("\n- Artifact: " + p)
			}
			prompt += hb.String()
		}
		prompt += fmt.Sprintf(
			"\n\nStage identity env vars are set: BRIGHT_RUN_ID=%s BRIGHT_STEP_ID=%s BRIGHT_STEP_TOKEN=%s BRIGHT_ARTIFACTS_DIR=%s (plus BRIGHT_PANE_ID, BRIGHT_TASK_ID, BRIGHT_MANIFEST).\n"+
				"When this stage is complete, report completion + any created file paths via CLI:\n"+
				"  bright pipeline complete_step --summary \"<summary>\" --artifacts \"<path1>,<path2>\"\n"+
				"(or report files mid-stage with `bright pipeline report_artifact --path <file>`).",
			runID, step.ID, stepToken, handoff.artifactsDir,
		)

		if e.mux == nil {
			return "agent step queued (headless): " + prompt, nil
		}
		env := append(append([]string(nil), baseEnv...), "BRIGHT_STEP_TOKEN="+stepToken)
		var hSpec *mux.HarnessSpec
		if e.store != nil {
			if rec, herr := e.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); herr == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
		}
		info, err := e.mux.Spawn(mux.SpawnOptions{
			Title:         fmt.Sprintf("%s · %s", pipeTitle, step.Name),
			Harness:       harness,
			HarnessSpec:   hSpec,
			Cwd:           cwd,
			TaskID:        taskID,
			InitialPrompt: prompt,
			Env:           env,
		})
		if err != nil {
			return "", err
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
		if handoff.worktreeID != "" {
			paneProps["worktreeId"] = handoff.worktreeID
		}
		if handoff.repoID != "" {
			paneProps["repoId"] = handoff.repoID
		}
		_, _ = e.store.Upsert(ctx, "pane", info.ID, paneProps)
		if taskID != "" {
			_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: info.ID}, "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		if onProgress != nil {
			onProgress("running", info.ID, stepToken, fmt.Sprintf("Running %s in %s — waiting for MCP pipeline.complete_step (v pane · a advance · x cancel)", harness, info.ID), fmt.Sprintf("Spawned %s pane %s (run=%s step=%s)...", harness, info.ID, runID, step.ID))
		}
		return e.waitForAgentStep(ctx, runID, step.ID, info.ID, stepToken, harness, advanceCh, onProgress)

	default:
		return "", fmt.Errorf("unknown step kind %q", step.Kind)
	}
}

// waitForAgentStep blocks serially until the spawned agent reports completion via
// MCP/CLI `pipeline.complete_step` (persisted as a verified `step_signal` record in
// SQLite WAL using BRIGHT_RUN_ID, BRIGHT_STEP_ID, BRIGHT_PANE_ID, BRIGHT_STEP_TOKEN),
// exits cleanly, is manually advanced (`a`), or the pipeline run is cancelled (`x`).
func (e *Engine) waitForAgentStep(ctx context.Context, runID, stepID, paneID, stepToken, harness string, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (string, error) {
	started := time.Now()
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	lastReport := time.Time{}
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
			_ = e.mux.Stop(paneID)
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

			if onProgress != nil && time.Since(lastReport) >= 1500*time.Millisecond {
				lastReport = time.Now()
				summary := fmt.Sprintf("Running %s in %s (%s) — awaiting pipeline.complete_step (v pane · a advance · x cancel)", harness, paneID, time.Since(started).Truncate(time.Second))
				stepSt := "running"
				if info.Status == "needs_input" {
					stepSt = "needs_input"
					summary = fmt.Sprintf("%s (%s) waiting for input — press v to open pane", harness, paneID)
				} else if !idleSince.IsZero() && time.Since(idleSince) >= 10*time.Second {
					stepSt = "needs_input"
					summary = fmt.Sprintf("%s (%s) is idle — press a to advance or v to inspect", harness, paneID)
				}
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

func (e *Engine) persistRun(ctx context.Context, ref domain.Ref, status, curStep, summary string, logs []StepResult) {
	_, _ = e.store.Patch(ctx, ref, map[string]any{
		"status":      status,
		"currentStep": curStep,
		"summary":     summary,
		"stepLogs":    logs,
	})
}

// LoadSteps prefers first-class `kind="step"` records belonging to pipeRec (sorted by `order`),
// falling back to the embedded `steps` JSON array when no standalone step records exist.
// LoadStepRecords resolves the ordered step records attached to pipeRec via many-to-many
// `has_step` relations (ordered by edge `meta.order`), falling back to legacy `pipelineId`
// links only if no `has_step` relations exist yet.
func LoadStepRecords(ctx context.Context, st *store.Store, pipeRec domain.Record) ([]domain.Record, error) {
	if st == nil {
		return nil, nil
	}
	rels, err := st.Related(ctx, pipeRec.Ref(), "has_step")
	if err == nil {
		type orderedStep struct {
			rec   domain.Record
			order int
		}
		var attached []orderedStep
		seen := map[string]bool{}
		for _, rel := range rels {
			if rel.From != pipeRec.Ref() || rel.To.Kind != "step" || seen[rel.To.ID] {
				continue
			}
			rec, gerr := st.Get(ctx, rel.To)
			if gerr != nil {
				continue
			}
			seen[rel.To.ID] = true
			ord := relationOrder(rel.Meta, rec.IntProp("order"))
			attached = append(attached, orderedStep{rec: rec, order: ord})
		}
		if len(attached) > 0 {
			sort.SliceStable(attached, func(i, j int) bool {
				if attached[i].order != attached[j].order {
					return attached[i].order < attached[j].order
				}
				return attached[i].rec.ID < attached[j].rec.ID
			})
			out := make([]domain.Record, len(attached))
			for i, item := range attached {
				out[i] = item.rec
			}
			return out, nil
		}
	}

	// Legacy 1:N fallback for records/tests that set step.pipelineId directly.
	recs, err := st.List(ctx, domain.Query{
		Kind:    "step",
		Filters: map[string]string{"pipelineId": pipeRec.ID},
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(recs, func(i, j int) bool {
		oi, oj := recs[i].IntProp("order"), recs[j].IntProp("order")
		if oi != oj {
			return oi < oj
		}
		return recs[i].ID < recs[j].ID
	})
	return recs, nil
}

func relationOrder(meta map[string]any, fallback int) int {
	if meta != nil {
		switch v := meta["order"].(type) {
		case int:
			if v > 0 {
				return v
			}
		case int64:
			if v > 0 {
				return int(v)
			}
		case float64:
			if v > 0 {
				return int(v)
			}
		}
	}
	return fallback
}

func LoadSteps(ctx context.Context, st *store.Store, pipeRec domain.Record) []StepSpec {
	if st != nil {
		recs, err := LoadStepRecords(ctx, st, pipeRec)
		if err == nil && len(recs) > 0 {
			out := make([]StepSpec, 0, len(recs))
			for _, rec := range recs {
				name := rec.StringProp("name")
				if name == "" {
					name = rec.Title()
				}
				kind := rec.StringProp("stepKind")
				if kind == "" {
					kind = "agent"
				}
				var stepArgs map[string]any
				if rawArgs, ok := rec.Props["args"]; ok && rawArgs != nil {
					if b, err := json.Marshal(rawArgs); err == nil {
						_ = json.Unmarshal(b, &stepArgs)
					}
				}
				out = append(out, StepSpec{
					ID:      rec.ID,
					Name:    name,
					Kind:    kind,
					Command: rec.StringProp("command"),
					Expect:  rec.StringProp("expect"),
					Harness: rec.StringProp("harness"),
					Prompt:  rec.StringProp("prompt"),
					Action:  rec.StringProp("action"),
					Args:    stepArgs,
				})
			}
			return out
		}
	}
	return ParseSteps(pipeRec)
}

// ParseSteps decodes a pipeline record's `steps` property into typed StepSpecs.
func ParseSteps(rec domain.Record) []StepSpec {
	raw, ok := rec.Props["steps"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepSpec
	_ = json.Unmarshal(b, &out)
	return out
}

// ParseStepLogs decodes a run record's `stepLogs` property into StepResults.
func ParseStepLogs(rec domain.Record) []StepResult {
	raw, ok := rec.Props["stepLogs"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepResult
	_ = json.Unmarshal(b, &out)
	return out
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
	return s[:max] + "…"
}
