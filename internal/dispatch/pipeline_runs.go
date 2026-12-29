package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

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

func (d *Dispatcher) findRunByStatuses(ctx context.Context, explicitID string, limit int, statuses ...string) string {
	if explicitID != "" {
		return explicitID
	}
	if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: limit}); err == nil {
		for _, r := range runs {
			if len(statuses) == 0 || slices.Contains(statuses, r.StringProp("status")) {
				return r.ID
			}
		}
	}
	return ""
}

func (d *Dispatcher) controlPipelinePause(ctx context.Context, actionID string, args map[string]any, pause bool) (Result, error) {
	wantStatuses := []string{"paused"}
	emptyErr, verb, nextStatus, summary := "no paused pipeline run to resume", "Resumed", "running", "Resumed pipeline run..."
	if pause {
		wantStatuses = []string{"running", "needs_input", "queued"}
		emptyErr, verb, nextStatus, summary = "no active pipeline run to pause", "Paused", "paused", "Paused — press P or run pipeline.resume to continue"
	}
	runID := d.findRunByStatuses(ctx, strArg(args, "runId"), 20, wantStatuses...)
	if runID == "" {
		return Result{}, errors.New(emptyErr)
	}
	handled := false
	if pauser, ok := d.pipeline.(pipeline.Pauser); ok && pauser != nil {
		if pause {
			handled = pauser.Pause(runID)
		} else {
			handled = pauser.Resume(runID)
		}
	}
	runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
	if err != nil {
		if handled {
			return Result{ActionID: actionID, Message: verb + " pipeline run " + runID}, nil
		}
		return Result{}, err
	}
	if !handled {
		st := runRec.StringProp("status")
		if pause {
			if !slices.Contains([]string{"running", "needs_input", "queued", "paused"}, st) {
				return Result{}, fmt.Errorf("run %s cannot be paused from status %q", runID, st)
			}
		} else if st != "paused" {
			return Result{}, fmt.Errorf("run %s is not paused (status=%q)", runID, st)
		}
		if st != nextStatus {
			runRec, err = d.store.Patch(ctx, runRec.Ref(), map[string]any{"status": nextStatus, "summary": summary})
			if err != nil {
				return Result{}, err
			}
		}
	}
	return Result{ActionID: actionID, Message: verb + " pipeline run " + runID, Done: runRec}, nil
}

// dispatchPipelineRuns starts, stops and shows the runs of pipelines.
func (d *Dispatcher) dispatchPipelineRuns(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "pipeline.run":
		id, taskID := strArg(args, "id"), strArg(args, "taskId")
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
		if status := runRec.StringProp("status"); wait && status != "passed" {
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
		runID := d.findRunByStatuses(ctx, strArg(args, "runId"), 10, "running", "needs_input", "paused", "queued")
		if runID == "" {
			return Result{}, true, errors.New("no active pipeline run to cancel")
		}
		if !d.pipeline.Cancel(runID) {
			return Result{}, true, fmt.Errorf("run %s is not currently active in this session", runID)
		}
		return Result{ActionID: actionID, Message: "Cancelled pipeline run " + runID}, true, nil

	case "pipeline.pause", "pipeline.resume":
		res, err := d.controlPipelinePause(ctx, actionID, args, actionID == "pipeline.pause")
		return res, true, err

	case "pipeline.open_pane":
		runID := d.findRunByStatuses(ctx, strArg(args, "runId"), 1)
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
			ActionID: actionID, Message: "Opened pipeline pane " + paneID,
			Done: map[string]any{"paneId": paneID, "runId": runID}, UIEffect: "focus_agents",
		}, true, nil
	}
	return Result{}, false, nil
}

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
