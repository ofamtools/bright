package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/ondone"
)

func (d *Dispatcher) completeTask(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	id := strArg(args, "id")
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
	if err != nil {
		return Result{}, err
	}
	states := d.taskListStates(ctx, rec)
	doneStatus := terminalStateName(states)
	if explicit := strArg(args, "status"); explicit != "" {
		doneStatus = explicit
	}
	updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", doneStatus)
	if err != nil {
		return Result{}, err
	}
	cascaded := 0
	if boolArg(args, "cascadeSubtasks", true) {
		cascaded = d.cascadeTaskTerminal(ctx, id, doneStatus)
	}
	msg := fmt.Sprintf("Completed %s", updated.Title())
	if cascaded > 0 {
		msg = fmt.Sprintf("Completed %s (+%d subtask(s))", updated.Title(), cascaded)
	}
	return Result{ActionID: actionID, Message: msg, Done: updated}, nil
}

func (d *Dispatcher) finishTask(ctx context.Context, args map[string]any) (Result, error) {
	id := strArg(args, "id")
	if id == "" {
		return Result{}, errors.New("id is required")
	}
	taskRec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
	if err != nil {
		return Result{}, err
	}
	laneID := cmp.Or(strArg(args, "laneId"), taskRec.StringProp("laneId"))
	paneID := d.currentStorePaneID(ctx)
	od := ondone.Resolve(ctx, d.store, ondone.Query{
		TaskID: id,
		LaneID: laneID,
		PaneID: paneID,
		Cwd:    taskRec.StringProp("cwd"),
	})

	doneStatus := cmp.Or(strArg(args, "status"), terminalStateName(d.taskListStates(ctx, taskRec)))
	tr := domain.PropertyTransition{
		Kind:      "task",
		ID:        taskRec.ID,
		Title:     taskRec.Title(),
		Property:  "status",
		FromValue: taskRec.StringProp("status"),
		ToValue:   doneStatus,
		TaskID:    taskRec.ID,
		LaneID:    od.LaneID,
		RepoID:    od.RepoID,
		ProjectID: od.ProjectID,
		PaneID:    paneID,
	}
	mergedArgs := domain.ExpandRuleArgs(od.ActionArgs, tr)
	for k, v := range jsonMapArg(args, "args") {
		mergedArgs[k] = v
	}

	runOnDone := boolArg(args, "runOnDone", true)
	wouldRun := runOnDone && od.Action != "" && od.Action != "task.finish"
	if boolArg(args, "dryRun", false) {
		msg := fmt.Sprintf("Dry-run finish %s (no on-done action)", taskRec.Title())
		if wouldRun {
			msg = fmt.Sprintf("Dry-run finish %s -> %s", taskRec.Title(), od.Action)
		}
		return Result{
			ActionID: "task.finish",
			Message:  msg,
			Data: map[string]any{
				"dryRun":       true,
				"resolved":     od,
				"expandedArgs": mergedArgs,
				"wouldRun":     wouldRun,
			},
		}, nil
	}

	completeArgs := map[string]any{
		"id":              id,
		"cascadeSubtasks": boolArg(args, "cascadeSubtasks", true),
	}
	if s := strArg(args, "status"); s != "" {
		completeArgs["status"] = s
	}
	compRes, err := d.completeTask(ctx, "task.finish", completeArgs)
	if err != nil {
		return Result{}, err
	}

	data := map[string]any{
		"task":         compRes.Done,
		"resolved":     od,
		"expandedArgs": mergedArgs,
		"ranOnDone":    false,
	}
	if od.Guidance != "" {
		data["guidance"] = od.Guidance
	}
	msg := compRes.Message
	var warnings []string
	if wouldRun {
		onDoneRes, onErr := d.Execute(ctx, od.Action, mergedArgs)
		if onErr != nil {
			return Result{}, fmt.Errorf("completed task %s, but on-done action %q failed: %w", id, od.Action, onErr)
		}
		data["ranOnDone"] = true
		data["onDoneAction"] = od.Action
		data["onDoneResult"] = onDoneRes
		msg = fmt.Sprintf("%s; ran %s", msg, od.Action)
		warnings = append(warnings, onDoneRes.Warnings...)
	} else if od.Guidance != "" {
		msg = fmt.Sprintf("%s — %s", msg, od.Guidance)
	}
	return Result{
		ActionID: "task.finish",
		Message:  msg,
		Done:     data,
		Warnings: warnings,
	}, nil
}
