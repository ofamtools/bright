// Package agenttasks implements first-class agent_task lifecycle verbs across CLI, MCP, palette, and keybindings.
package agenttasks

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionIDs returns every catalog action ID handled by agenttasks.
func ActionIDs() []string {
	return []string{
		"agent_task.create",
		"agent_task.set_status",
		"agent_task.add_update",
	}
}

type handlerFunc func(context.Context, tailorkit.Env, map[string]any) (tailorkit.Outcome, error)

// Run executes one agent_task verb.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	handlers := map[string]handlerFunc{
		"agent_task.create":     runCreate,
		"agent_task.set_status": runSetStatus,
		"agent_task.add_update": runAddUpdate,
	}
	if fn, ok := handlers[actionID]; ok {
		return fn(ctx, env, args)
	}
	return tailorkit.Outcome{}, fmt.Errorf("unknown agent_task action %q", actionID)
}

func validateStatus(raw string) (domain.AgentTaskStatus, error) {
	status := strings.ToLower(strings.TrimSpace(raw))
	valid := domain.AgentTaskStatuses()
	if !slices.Contains(valid, status) {
		return "", fmt.Errorf("invalid agentStatus %q (expected one of: %s)", raw, strings.Join(valid, ", "))
	}
	return domain.AgentTaskStatus(status), nil
}

func runCreate(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	title, err := tailorkit.ReqArg("agent_task.create", args, "title")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rawStatus := cmp.Or(tailorkit.StrArg(args, "agentStatus"), string(domain.AgentTaskRequested))
	status, err := validateStatus(rawStatus)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID := tailorkit.StrArg(args, "paneId")
	taskID := tailorkit.StrArg(args, "taskId")
	laneID := tailorkit.StrArg(args, "laneId")
	projectID := tailorkit.StrArg(args, "projectId")
	if paneID != "" && (taskID == "" || laneID == "") {
		if pane, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
			taskID = cmp.Or(taskID, strings.TrimSpace(pane.StringProp("taskId")))
			laneID = cmp.Or(laneID, strings.TrimSpace(pane.StringProp("laneId")))
		}
	}
	props := map[string]any{
		"title":       title,
		"agentStatus": string(status),
		"unread":      true,
	}
	for k, v := range map[string]string{
		"request":   tailorkit.StrArg(args, "request"),
		"paneId":    paneID,
		"taskId":    taskID,
		"laneId":    laneID,
		"projectId": projectID,
	} {
		if v != "" {
			props[k] = v
		}
	}
	rec, err := env.Store.Create(ctx, "agent_task", "", props)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if taskID != "" {
		_, _ = env.Store.Relate(ctx, rec.Ref(), "tracks", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	if env.InheritProjs != nil {
		var explicit []string
		if projectID != "" {
			explicit = []string{projectID}
		}
		var parents []domain.Ref
		for _, r := range []domain.Ref{{Kind: "pane", ID: paneID}, {Kind: "task", ID: taskID}, {Kind: "lane", ID: laneID}} {
			if r.ID != "" {
				parents = append(parents, r)
			}
		}
		env.InheritProjs(ctx, rec, explicit, parents...)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Created agent task %s (%s)", rec.Title(), status),
		Data:    rec,
		Done:    rec,
	}, nil
}

func runSetStatus(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("agent_task.set_status", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rawStatus, err := tailorkit.ReqArg("agent_task.set_status", args, "agentStatus")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	status, err := validateStatus(rawStatus)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "agent_task", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	updated, err := applyUpdate(ctx, env, rec, status, true, tailorkit.StrArg(args, "update"), tailorkit.StrArg(args, "evidence"), tailorkit.StrArg(args, "turnId"), tailorkit.StrArg(args, "paneId"))
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Updated %s -> %s", updated.Title(), status),
		Data:    updated,
		Done:    updated,
	}, nil
}

func runAddUpdate(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("agent_task.add_update", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	updateText, err := tailorkit.ReqArg("agent_task.add_update", args, "update")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "agent_task", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	status := domain.AgentTaskStatusOf(rec)
	setStatus := false
	if rawStatus := tailorkit.StrArg(args, "agentStatus"); rawStatus != "" {
		validated, verr := validateStatus(rawStatus)
		if verr != nil {
			return tailorkit.Outcome{}, verr
		}
		status = validated
		setStatus = true
	}
	updated, err := applyUpdate(ctx, env, rec, status, setStatus, updateText, tailorkit.StrArg(args, "evidence"), tailorkit.StrArg(args, "turnId"), tailorkit.StrArg(args, "paneId"))
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Added update to %s (%s)", updated.Title(), status),
		Data:    updated,
		Done:    updated,
	}, nil
}

func applyUpdate(ctx context.Context, env tailorkit.Env, rec domain.Record, status domain.AgentTaskStatus, setStatus bool, updateText, evidenceText, turnID, paneID string) (domain.Record, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	paneID = cmp.Or(paneID, strings.TrimSpace(rec.StringProp("paneId")))
	patch := map[string]any{}
	if setStatus {
		patch["agentStatus"] = string(status)
	}
	if updateText != "" {
		updates := domain.ParseAgentTaskUpdates(rec)
		updates = append(updates, domain.AgentTaskUpdate{
			At:      now,
			TurnID:  turnID,
			PaneID:  paneID,
			Status:  status,
			Summary: updateText,
		})
		patch["updates"] = updates
	}
	if evidenceText != "" {
		ev := domain.ParseAgentTaskEvidence(rec)
		ev = append(ev, domain.AgentTaskEvidence{
			TurnID:    turnID,
			PaneID:    paneID,
			At:        now,
			Quote:     evidenceText,
			Highlight: evidenceText,
		})
		patch["evidence"] = ev
	}
	if turnID != "" {
		patch["lastTurnId"] = turnID
	}
	if len(patch) == 0 {
		return rec, nil
	}
	updated, err := env.Store.Patch(ctx, rec.Ref(), patch)
	if err != nil {
		return domain.Record{}, err
	}
	if turnID != "" {
		_, _ = env.Store.Relate(ctx, rec.Ref(), "from_turn", domain.Ref{Kind: "turn", ID: turnID}, nil)
	}
	return updated, nil
}
