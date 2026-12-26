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
	"bright/internal/store"
)

func (d *Dispatcher) dispatchPipelineAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "pipeline.list":
		recs, err := d.store.List(ctx, domain.Query{Kind: "pipeline"})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pipeline(s)", len(recs)), Data: recs}, true, nil

	case "pipeline.run":
		id := strArg(args, "id")
		taskID := strArg(args, "taskId")
		if d.pipeline == nil {
			return Result{}, true, errors.New("pipeline engine not configured")
		}
		runRec, err := d.pipeline.RunForTask(ctx, id, taskID)
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, runRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pipeline", ID: id})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pipeline %s -> %s (%s)", id, runRec.StringProp("status"), runRec.ID), Done: runRec}, true, nil

	case "pipeline.status":
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: strArg(args, "runId")})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Run %s: %s", runRec.ID, runRec.StringProp("status")), Data: runRec}, true, nil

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

	case "pipeline.cancel":
		if d.pipeline == nil {
			return Result{}, true, errors.New("pipeline engine not configured")
		}
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 10}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" || st == "paused" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, true, errors.New("no active pipeline run to cancel")
		}
		if !d.pipeline.Cancel(runID) {
			return Result{}, true, fmt.Errorf("run %s is not currently active in this session", runID)
		}
		return Result{ActionID: actionID, Message: "Cancelled pipeline run " + runID}, true, nil

	case "pipeline.pause":
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 20}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" || st == "queued" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, true, errors.New("no active pipeline run to pause")
		}
		paused := false
		if pauser, ok := d.pipeline.(pipeline.Pauser); ok && pauser != nil {
			paused = pauser.Pause(runID)
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			if paused {
				return Result{ActionID: actionID, Message: "Paused pipeline run " + runID}, true, nil
			}
			return Result{}, true, err
		}
		if !paused {
			st := runRec.StringProp("status")
			if st != "running" && st != "needs_input" && st != "queued" && st != "paused" {
				return Result{}, true, fmt.Errorf("run %s cannot be paused from status %q", runID, st)
			}
			if st != "paused" {
				runRec, err = d.store.Patch(ctx, runRec.Ref(), map[string]any{
					"status":  "paused",
					"summary": "Paused — press P or run pipeline.resume to continue",
				})
				if err != nil {
					return Result{}, true, err
				}
			}
		}
		return Result{ActionID: actionID, Message: "Paused pipeline run " + runID, Done: runRec}, true, nil

	case "pipeline.resume":
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 20}); err == nil {
				for _, r := range runs {
					if r.StringProp("status") == "paused" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, true, errors.New("no paused pipeline run to resume")
		}
		resumed := false
		if pauser, ok := d.pipeline.(pipeline.Pauser); ok && pauser != nil {
			resumed = pauser.Resume(runID)
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			if resumed {
				return Result{ActionID: actionID, Message: "Resumed pipeline run " + runID}, true, nil
			}
			return Result{}, true, err
		}
		if !resumed {
			if st := runRec.StringProp("status"); st != "paused" {
				return Result{}, true, fmt.Errorf("run %s is not paused (status=%q)", runID, st)
			}
			runRec, err = d.store.Patch(ctx, runRec.Ref(), map[string]any{
				"status":  "running",
				"summary": "Resumed pipeline run...",
			})
			if err != nil {
				return Result{}, true, err
			}
		}
		return Result{ActionID: actionID, Message: "Resumed pipeline run " + runID, Done: runRec}, true, nil

	case "pipeline.open_pane":
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 1}); err == nil && len(runs) > 0 {
				runID = runs[0].ID
			}
		}
		if runID == "" {
			return Result{}, true, errors.New("no pipeline run selected")
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			return Result{}, true, err
		}
		logs := pipeline.ParseStepLogs(runRec)
		paneID := ""
		for i := len(logs) - 1; i >= 0; i-- {
			if logs[i].PaneID != "" {
				paneID = logs[i].PaneID
				if logs[i].Status == "running" || logs[i].Status == "needs_input" {
					break
				}
			}
		}
		if paneID == "" {
			return Result{}, true, fmt.Errorf("run %s has no live agent pane yet", runID)
		}
		return Result{
			ActionID: actionID,
			Message:  "Opened pipeline pane " + paneID,
			Done:     map[string]any{"paneId": paneID, "runId": runID},
			UIEffect: "focus_agents",
		}, true, nil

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

	case "pipeline.pick":
		return Result{ActionID: actionID, Message: "Open picker: " + actionID, UIEffect: actionID, Meta: args}, true, nil

	case "step.create", "pipeline.add_step":
		pipeID := strArg(args, "pipelineId")
		if actionID == "pipeline.add_step" && pipeID == "" {
			return Result{}, true, errors.New("pipelineId is required")
		}
		name := strArg(args, "name")
		if name == "" {
			return Result{}, true, errors.New("name is required")
		}
		stepKind := strArg(args, "stepKind")
		if stepKind == "" {
			stepKind = "agent"
		}
		props := map[string]any{
			"name":     name,
			"title":    name,
			"expect":   strArg(args, "expect"),
			"action":   strArg(args, "action"),
			"stepKind": stepKind,
			"harness":  strArg(args, "harness"),
			"prompt":   strArg(args, "prompt"),
			"command":  strArg(args, "command"),
		}
		if set := jsonMapArg(args, "args"); len(set) > 0 { // what the action of the step needs
			props["args"] = set
		}
		rec, err := d.store.Create(ctx, "step", "", props)
		if err != nil {
			return Result{}, true, err
		}
		if pipeID != "" {
			order := intArg(args, "order")
			if order <= 0 {
				if pipeRec, perr := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}); perr == nil {
					existing, _ := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
					order = (len(existing) + 1) * 10
				} else {
					order = 10
				}
			}
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}, "has_step", rec.Ref(), map[string]any{"order": order})
			return Result{ActionID: actionID, Message: fmt.Sprintf("Added step %s to %s", rec.Title(), pipeID), Done: rec}, true, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created reusable step %s", rec.Title()), Done: rec}, true, nil

	case "pipeline.attach_step":
		pipeID := strArg(args, "pipelineId")
		stepID := strArg(args, "stepId")
		if pipeID == "" || stepID == "" {
			return Result{}, true, errors.New("pipelineId and stepId are required")
		}
		pipeRec, err := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
		if err != nil {
			return Result{}, true, err
		}
		stepRec, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: stepID})
		if err != nil {
			return Result{}, true, err
		}
		order := intArg(args, "order")
		if order <= 0 {
			existing, _ := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
			order = (len(existing) + 1) * 10
		}
		rel, err := d.store.Relate(ctx, pipeRec.Ref(), "has_step", stepRec.Ref(), map[string]any{"order": order})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached step %s to %s (order=%d)", stepRec.Title(), pipeRec.Title(), order), Done: rel}, true, nil

	case "pipeline.detach_step", "pipeline.remove_step":
		pipeID := strArg(args, "pipelineId")
		stepID := strArg(args, "stepId")
		if pipeID == "" || stepID == "" {
			return Result{}, true, errors.New("pipelineId and stepId are required")
		}
		if err := d.store.Unrelate(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}, "has_step", domain.Ref{Kind: "step", ID: stepID}); err != nil {
			return Result{}, true, err
		}
		// A pipeline without links takes the steps that name it, so the name goes too.
		if step, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: stepID}); err == nil && step.StringProp("pipelineId") == pipeID {
			if _, err := d.store.Patch(store.Automatic(ctx), step.Ref(), map[string]any{"pipelineId": nil}); err != nil {
				return Result{}, true, err
			}
		}
		if actionID == "pipeline.remove_step" && boolArg(args, "delete", false) {
			if _, err := d.store.Archive(ctx, domain.Ref{Kind: "step", ID: stepID}); err != nil && !errors.Is(err, store.ErrNotFound) {
				return Result{}, true, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed & archived step %s from %s", stepID, pipeID)}, true, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Detached step %s from %s (step preserved)", stepID, pipeID)}, true, nil

	case "step.move", "pipeline.move_step":
		id := strArg(args, "id")
		if id == "" {
			id = strArg(args, "stepId")
		}
		dir := strArg(args, "direction")
		cur, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		pipeID := strArg(args, "pipelineId")
		if pipeID == "" {
			pipeID = cur.StringProp("pipelineId")
		}
		if pipeID == "" {
			// Infer from first incoming has_step relation.
			rels, _ := d.store.Related(ctx, cur.Ref(), "has_step")
			for _, r := range rels {
				if r.To == cur.Ref() && r.From.Kind == "pipeline" {
					pipeID = r.From.ID
					break
				}
			}
		}
		pipeRec, err := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
		if err != nil {
			return Result{}, true, err
		}
		steps, err := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
		if err != nil {
			return Result{}, true, err
		}
		idx := -1
		for i, s := range steps {
			if s.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return Result{}, true, store.ErrNotFound
		}
		swapIdx := idx - 1
		if dir == "down" {
			swapIdx = idx + 1
		}
		if swapIdx >= 0 && swapIdx < len(steps) {
			steps[idx], steps[swapIdx] = steps[swapIdx], steps[idx]
			for i, s := range steps {
				_, _ = d.store.Relate(ctx, pipeRec.Ref(), "has_step", s.Ref(), map[string]any{"order": (i + 1) * 10})
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Moved step %s %s in %s", cur.Title(), dir, pipeRec.Title())}, true, nil
	}
	return Result{}, false, nil
}
