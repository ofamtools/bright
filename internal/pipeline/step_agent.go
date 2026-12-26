package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
)

// StepSignalID returns the deterministic store record ID for a run+step completion signal.
func StepSignalID(runID, stepID string) string {
	return runID + ":" + stepID
}

func newStepToken() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// agentStep gives a step to an agent in a pane of its own and waits until it is done.
func (e *Engine) agentStep(ctx context.Context, step StepSpec, pipeTitle string, handoff stepHandoff, baseEnv []string, advanceCh <-chan string, onProgress func(stepStatus, paneID, token, summary, output string)) (any, string, error) {
	m := handoff.manifest
	runID, pipelineID, taskID, cwd := m.RunID, m.PipelineID, m.TaskID, domain.ResolveCwd(m.Cwd)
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

	e.planCheckIns(ctx, runID, stepID, paneID, stepToken)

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
