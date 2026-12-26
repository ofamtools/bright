package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/pipeline"
)

// dispatchPipelineAnswers ends a step that waits: by a person, or by its agent.
func (d *Dispatcher) dispatchPipelineAnswers(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "pipeline.advance":
		if d.pipeline == nil {
			return Result{}, true, errors.New("pipeline engine not configured")
		}
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 10}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, true, errors.New("no active pipeline run waiting to advance")
		}
		if !d.pipeline.Advance(runID, strArg(args, "note")) {
			return Result{}, true, fmt.Errorf("run %s is not currently waiting in this session", runID)
		}
		return Result{ActionID: actionID, Message: "Advanced pipeline run " + runID}, true, nil

	case "pipeline.complete_step":
		if strArg(args, "answer") != "" || strArg(args, "reason") != "" {
			return Result{}, true, domain.NotBuilt("an answer of a step")
		}
		runID := strArg(args, "runId")
		if runID == "" {
			runID = strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID"))
		}
		stepID := strArg(args, "stepId")
		if stepID == "" {
			stepID = strings.TrimSpace(os.Getenv("BRIGHT_STEP_ID"))
		}
		paneID := strArg(args, "paneId")
		if paneID == "" {
			paneID = strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID"))
		}
		token := strArg(args, "token")
		if token == "" {
			token = strings.TrimSpace(os.Getenv("BRIGHT_STEP_TOKEN"))
		}
		status := strArg(args, "status")
		if status == "" {
			status = "passed"
		}
		summary := strArg(args, "summary")
		if runID == "" || stepID == "" {
			return Result{}, true, errors.New("runId and stepId are required (pass args or inherit BRIGHT_RUN_ID / BRIGHT_STEP_ID)")
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			return Result{}, true, fmt.Errorf("unknown pipeline run %q: %w", runID, err)
		}
		// Verify step identity, pane ID, and per-step token against the run's stepLogs.
		logs := pipeline.ParseStepLogs(runRec)
		var matched *pipeline.StepResult
		for i := range logs {
			if logs[i].ID == stepID {
				matched = &logs[i]
				break
			}
		}
		if matched == nil {
			return Result{}, true, fmt.Errorf("step %q not found on run %q", stepID, runID)
		}
		if matched.Token != "" && token != matched.Token {
			return Result{}, true, fmt.Errorf("invalid step token for run %s step %s", runID, stepID)
		}
		if matched.PaneID != "" && paneID != "" && paneID != matched.PaneID {
			return Result{}, true, fmt.Errorf("paneId %q does not match active step pane %q", paneID, matched.PaneID)
		}
		sigID := pipeline.StepSignalID(runID, stepID)
		reportedArtifacts := pipeline.ParseArtifactPaths(args["artifacts"])
		registeredArtifacts := pipeline.RegisterArtifacts(ctx, d.store, runID, runRec.StringProp("taskId"), paneID, stepID, reportedArtifacts)
		sigRec, err := d.store.Upsert(ctx, "step_signal", sigID, map[string]any{
			"title":       fmt.Sprintf("Step %s (%s)", stepID, status),
			"runId":       runID,
			"stepId":      stepID,
			"paneId":      paneID,
			"token":       token,
			"status":      status,
			"summary":     summary,
			"artifacts":   registeredArtifacts,
			"completedAt": time.Now().UTC().Format(time.RFC3339),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Recorded %s completion for run %s step %s (%d artifact(s))", status, runID, stepID, len(registeredArtifacts)),
			Done:     sigRec,
		}, true, nil
	}
	return Result{}, false, nil
}
