package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"bright/internal/domain"
	"bright/internal/pipeline"
)

// valuesArg are the values for a run. A text that is no JSON object is an error, not no values.
func valuesArg(args map[string]any) (map[string]any, error) {
	values := jsonMapArg(args, "values")
	if raw, given := args["values"]; len(values) == 0 && given && raw != nil {
		if text := strArg(args, "values"); text != "" && text != "{}" && text != "map[]" {
			return nil, fmt.Errorf("values has to be a JSON object such as {\"name\": \"text\"}, not %s", text)
		}
	}
	return values, nil
}

func (d *Dispatcher) startPipeline(ctx context.Context, req pipeline.RunRequest) (domain.Record, error) {
	if starter, ok := d.pipeline.(pipeline.Starter); ok {
		return starter.Start(ctx, req)
	}
	if len(req.Values) > 0 || req.NoWait {
		return domain.Record{}, errors.New("this Bright can start a pipeline neither with values nor without waiting")
	}
	return d.pipeline.RunForTask(ctx, req.PipelineID, req.TaskID)
}

// dispatchPipelineRuns starts, stops and shows the runs of pipelines.
func (d *Dispatcher) dispatchPipelineRuns(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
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
		values, err := valuesArg(args)
		if err != nil {
			return Result{}, true, err
		}
		wait := boolArg(args, "wait", true)
		runRec, err := d.startPipeline(ctx, pipeline.RunRequest{PipelineID: id, TaskID: taskID, Values: values, NoWait: !wait, After: listArg(args, "after")})
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, runRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pipeline", ID: id})
		res := Result{ActionID: actionID, Message: fmt.Sprintf("Pipeline %s -> %s (%s)", id, runRec.StringProp("status"), runRec.ID), Done: runRec}
		if status := runRec.StringProp("status"); wait && status != "passed" { // whoever waited must not take it for a yes
			return res, true, fmt.Errorf("the run of %q ended as %s: %s", cmp.Or(runRec.Title(), id), status, runRec.StringProp("summary"))
		}
		return res, true, nil

	case "pipeline.status":
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: strArg(args, "runId")})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Run %s: %s", runRec.ID, runRec.StringProp("status")), Data: runRec}, true, nil

	case "pipeline.cancel":
		if d.pipeline == nil {
			return Result{}, true, errors.New("pipeline engine not configured")
		}
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 10}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" || st == "paused" || st == "queued" {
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

	case "pipeline.pick":
		return Result{ActionID: actionID, Message: "Open picker: " + actionID, UIEffect: actionID, Meta: args}, true, nil
	}
	return Result{}, false, nil
}

// runOfCaller is the run that a call is about, or that it comes from. An agent that outlived a restart
// has the ID of the run from before.
func (d *Dispatcher) runOfCaller(ctx context.Context, args map[string]any) string {
	id := cmp.Or(strArg(args, "runId"), strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID")))
	if id == "" {
		return ""
	}
	if run, err := d.store.RunNow(ctx, id); err == nil {
		return run.ID
	}
	return id
}
