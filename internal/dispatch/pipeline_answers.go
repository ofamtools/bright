package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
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
		if run, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID}); err == nil && !d.ownersHand(ctx) && pipeline.WaitsForAnswer(ctx, d.store, run) {
			return Result{}, true, errors.New("this step ends only when its agent says so with pipeline.complete_step, or the owner in Bright itself")
		}
		if !d.pipeline.Advance(runID, strArg(args, "note")) {
			return Result{}, true, fmt.Errorf("run %s is not currently waiting in this session", runID)
		}
		return Result{ActionID: actionID, Message: "Advanced pipeline run " + runID}, true, nil

	case "pipeline.complete_step":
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
		runRec, err := d.store.RunNow(ctx, runID)
		if err != nil {
			return Result{}, true, fmt.Errorf("unknown pipeline run %q: %w", runID, err)
		}
		runID = runRec.ID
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
		reason, err := fileOrText("reason", strArg(args, "reason"))
		if err != nil {
			return Result{}, true, err
		}
		handoff, err := fileOrText("handoff", strArg(args, "handoff"))
		if err != nil {
			return Result{}, true, err
		}
		answer, err := pipeline.CheckAnswer(ctx, d.store, runRec, *matched, paneID, strArg(args, "answer"), reason, handoff)
		if err != nil {
			return Result{}, true, err
		}
		if answer != "" && status != "passed" {
			return Result{}, true, fmt.Errorf("status %s and an answer do not go together: leave out the status", status)
		}
		given := pipeline.StepWord{Token: token, Status: status, Answer: answer, Reason: reason, Handoff: handoff}
		switch said, err := pipeline.SaidAlready(ctx, d.store, runRec, *matched, given); {
		case err != nil:
			return Result{}, true, err
		case said.ID != "":
			return Result{ActionID: actionID, Message: "The step has this answer already", Done: said}, true, nil
		}
		reportedArtifacts := pipeline.ParseArtifactPaths(args["artifacts"])
		registeredArtifacts := pipeline.RegisterArtifacts(ctx, d.store, runID, runRec.StringProp("taskId"), paneID, stepID, reportedArtifacts)
		signal := map[string]any{
			"title":       fmt.Sprintf("Step %s (%s)", stepID, status),
			"runId":       runID,
			"stepId":      stepID,
			"paneId":      paneID,
			"token":       token,
			"status":      status,
			"summary":     summary,
			"answer":      answer,
			"reason":      reason,
			"handoff":     handoff,
			"artifacts":   registeredArtifacts,
			"completedAt": time.Now().UTC().Format(time.RFC3339),
		}
		var sigRec domain.Record
		for {
			if sigRec, err = d.store.Upsert(ctx, "step_signal", pipeline.StepSignalID(runID, stepID), signal); err != nil {
				return Result{}, true, err
			}
			// A restart can have made another run of it just now.
			now, err := d.store.RunNow(ctx, runID)
			if err != nil || now.ID == runID {
				break
			}
			runID, signal["runId"] = now.ID, now.ID
		}
		if answer != "" {
			status = answer
		}
		kept := ""
		if matched.Token == "" {
			kept = ". The step does not wait now, so this is kept until it does"
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Recorded %s completion for run %s step %s (%d artifact(s))%s", status, runID, stepID, len(registeredArtifacts), kept),
			Done:     sigRec,
		}, true, nil
	}
	return Result{}, false, nil
}

// fileOrText is the given text, or that of the file that it names.
func fileOrText(what, given string) (string, error) {
	given = strings.TrimSpace(given)
	if given == "" || strings.Contains(given, "\n") {
		return given, nil
	}
	info, err := os.Stat(given)
	if err != nil || !info.Mode().IsRegular() {
		if filepath.IsAbs(given) && !strings.Contains(given, " ") {
			return "", fmt.Errorf("the %s names the file %s, and there is no such file", what, given)
		}
		looksLikeFile := strings.ContainsAny(given, `/\`) || strings.HasSuffix(given, ".md") || strings.HasSuffix(given, ".txt")
		if looksLikeFile && !strings.ContainsAny(given, " \t") {
			return "", fmt.Errorf("the %s looks like the name of a file, and %s is not there: give the whole path of the file, or write more than one word", what, given)
		}
		return given, nil
	}
	raw, err := os.ReadFile(given)
	if err != nil {
		return "", fmt.Errorf("read the %s: %w", what, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "", fmt.Errorf("the file %s with the %s is empty", given, what)
	}
	return strings.TrimSpace(string(raw)), nil
}
