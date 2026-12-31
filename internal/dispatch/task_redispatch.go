package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/redispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

// ActiveTaskPane returns the primary live non-shell agent pane attached to a task tree.
func (d *Dispatcher) ActiveTaskPane(ctx context.Context, taskID string) (mux.PaneInfo, bool) {
	if d.mux == nil || d.store == nil || strings.TrimSpace(taskID) == "" {
		return mux.PaneInfo{}, false
	}
	tree, err := d.store.TaskTree(ctx, taskID)
	if err != nil || len(tree) == 0 {
		return mux.PaneInfo{}, false
	}
	return redispatch.ActivePane(ctx, d.store, d.mux, tree, d.enrichPanesForTasks, TaskPromptTarget)
}

func (d *Dispatcher) dispatchTaskAgent(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	tree, err := d.store.TaskTree(ctx, strArg(args, "id"))
	if err != nil {
		return Result{}, err
	}
	taskRec := tree[0]
	existing, hasActive := redispatch.ActivePane(ctx, d.store, d.mux, tree, d.enrichPanesForTasks, TaskPromptTarget)
	if hasActive && strings.EqualFold(strArg(args, "redispatchMode"), "notify") {
		return d.notifyExistingTaskAgent(ctx, actionID, taskRec, tree, existing, strArg(args, "prompt"))
	}
	harness, profileID := d.taskProgram(ctx, taskRec, args, strArg(args, "prompt"))
	var projIDs []string
	if !boolArg(args, withoutProject, false) {
		projIDs = d.resolveInheritedProjects(ctx, parseStringListArg(args["projectId"]), taskRec.Ref())
	}
	prompt, newSummary, newIDs := redispatch.BuildSpawnPrompt(ctx, d.store, taskRec, tree, existing, hasActive, strArg(args, "prompt"), projIDs)
	spawnArgs := map[string]any{
		"harness": harness, "title": fmt.Sprintf("%s · %s", taskRec.Title(), harness),
		"cwd": cmp.Or(strArg(args, "cwd"), taskRec.StringProp("cwd")), "taskId": taskRec.ID, "profileId": profileID, "prompt": prompt,
	}
	passLaunchChoice(spawnArgs, args)
	if len(projIDs) > 0 {
		spawnArgs["projectId"] = projIDs[0]
	}
	spawnRes, err := d.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return Result{}, err
	}
	redispatch.MarkDispatched(ctx, d.store, taskRec, true)
	if !hasActive {
		return Result{ActionID: actionID, Message: fmt.Sprintf("Dispatched %s for %s (+%d subtasks)", harness, taskRec.ID, len(tree)-1), Done: spawnRes.Data, UIEffect: "focus_agents"}, nil
	}
	newPane, _ := spawnRes.Data.(domain.Record)
	if newPane.ID != "" {
		_, _ = d.store.Relate(ctx, newPane.Ref(), "coordinates_with", domain.Ref{Kind: "pane", ID: existing.ID}, nil)
	}
	headsUp := redispatch.PeerHeadsUpPrompt(taskRec, newPane.ID, newPane.Title(), harness, newSummary)
	sending, sendErr := d.SendToPane(ctx, PaneText{PaneID: existing.ID, Text: headsUp, TaskID: taskRec.ID, Feed: true})
	return Result{
		ActionID: actionID, Done: spawnRes.Data, UIEffect: "focus_agents",
		Message:  fmt.Sprintf("Dispatched new %s pane for %s and notified active pane %s to coordinate", harness, taskRec.ID, cmp.Or(existing.Title, existing.ID)),
		Meta:     map[string]any{"redispatchMode": "spawn", "existingPaneId": existing.ID, "newPaneId": newPane.ID, "newTaskIds": newIDs, "notifiedExisting": sendErr == nil},
		Warnings: redispatch.Warnings(sending.Sent, sending.Note(), sendErr, "could not notify existing pane: "),
	}, nil
}

func (d *Dispatcher) notifyExistingTaskAgent(ctx context.Context, actionID string, taskRec domain.Record, tree []domain.Record, existing mux.PaneInfo, customPrompt string) (Result, error) {
	newSummary, newIDs := redispatch.Summarize(redispatch.PendingOrNew(tree, taskRec.StringProp("dispatchedAt")))
	msg := redispatch.NotifyPrompt(taskRec, newSummary, store.FormatTaskTreePrompt(tree), customPrompt)
	sending, err := d.SendToPane(ctx, PaneText{PaneID: existing.ID, Text: msg, TaskID: taskRec.ID, Feed: true})
	if err != nil {
		return Result{}, err
	}
	if sending.Sent {
		if turn, ok := redispatch.RecordNotifyTurn(ctx, d.store, taskRec, existing, msg, d.turnInitiatedBy(ctx, d.paneRecord(ctx, existing.ID))); ok {
			d.applyInheritedProjects(ctx, turn, nil, taskRec.Ref(), domain.Ref{Kind: "pane", ID: existing.ID})
			d.scanUserPrompt(ctx, existing.ID, taskRec.ID, msg)
			workers.AutoTagAndSummarizeOutgoing(ctx, d.store, turn.ID, taskRec.ID, existing.ID)
		}
	}
	redispatch.MarkDispatched(ctx, d.store, taskRec, false)
	data := map[string]any{"redispatchMode": "notify", "paneId": existing.ID, "taskId": taskRec.ID, "newTaskIds": newIDs, "sent": sending.Sent}
	if sending.Message.ID != "" {
		data["messageId"] = sending.Message.ID
	}
	return Result{
		ActionID: actionID, Done: data, UIEffect: "focus_agents",
		Message:  fmt.Sprintf("Notified active pane %s of new/updated tasks on %s", cmp.Or(existing.Title, existing.ID), taskRec.ID),
		Meta:     map[string]any{"redispatchMode": "notify", "existingPaneId": existing.ID, "newTaskIds": newIDs},
		Warnings: redispatch.Warnings(sending.Sent, sending.Note(), nil, ""),
	}, nil
}
