package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func (d *Dispatcher) dispatchHandoffAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "handoff.create":
		return d.handoffCreate(ctx, actionID, args)
	case "handoff.consume":
		return d.handoffConsume(ctx, actionID, args)
	case "handoff.list":
		return d.handoffList(ctx, actionID, args)
	default:
		return Result{}, fmt.Errorf("unknown handoff action %q", actionID)
	}
}

func (d *Dispatcher) handoffCreate(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	var (
		body string
		err  error
	)
	if fileArg := strArg(args, "file"); fileArg != "" {
		body, err = fileOrText("handoff", fileArg)
		if err != nil {
			return Result{}, err
		}
	} else if rawBody := strArg(args, "body"); rawBody != "" {
		body, err = fileOrText("handoff", rawBody)
		if err != nil {
			return Result{}, err
		}
	}
	rawTitle := strArg(args, "title")
	if rawTitle == "" && body == "" {
		return Result{}, errors.New("body, file, or title is required")
	}

	usageMode, ok := domain.NormalizeHandoffUsageMode(strArg(args, "usageMode"))
	if !ok {
		return Result{}, fmt.Errorf("invalid usageMode %q: want %q or %q", strArg(args, "usageMode"), domain.HandoffUsageSingleUse, domain.HandoffUsageMultiUse)
	}

	sourcePaneID := d.currentStorePaneID(ctx)
	repoID := strArg(args, "repoId")
	laneID := strArg(args, "laneId")
	taskID := strArg(args, "taskId")
	projectID := strArg(args, "projectId")
	branch := strArg(args, "branch")
	files := strArg(args, "files")

	props := map[string]any{
		"title":     domain.HandoffTitleFromBody(rawTitle, body),
		"body":      body,
		"usageMode": usageMode,
		"status":    domain.HandoffStatusReady,
		"useCount":  0,
	}
	for _, kv := range [][2]string{
		{"sourcePaneId", sourcePaneID},
		{"repoId", repoID},
		{"laneId", laneID},
		{"taskId", taskID},
		{"projectId", projectID},
		{"branch", branch},
		{"files", files},
	} {
		if kv[1] != "" {
			props[kv[0]] = kv[1]
		}
	}
	if tags := parseStringListArg(args["tags"]); len(tags) > 0 {
		props["tags"] = tags
	}

	rec, err := d.store.Create(ctx, domain.HandoffKind, "", props)
	if err != nil {
		return Result{}, err
	}
	if sourcePaneID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "created_by", domain.Ref{Kind: "pane", ID: sourcePaneID}, nil)
	}
	if laneID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "for_lane", domain.Ref{Kind: "lane", ID: laneID}, nil)
	}
	if taskID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "for_task", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	if repoID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "for_repo", domain.Ref{Kind: "repo", ID: repoID}, nil)
	}
	if projectID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, domain.Ref{Kind: "project", ID: projectID}, nil)
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Created handoff %s (%s)", rec.ID, usageMode),
		Done:     rec,
	}, nil
}

func (d *Dispatcher) handoffConsume(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	paneID := cmp.Or(strArg(args, "paneId"), d.currentStorePaneID(ctx))
	handoffID := strArg(args, "handoffId")
	if handoffID == "" {
		handoffID = domain.HandoffEnvID()
	}
	if handoffID == "" && paneID != "" {
		if paneRec, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			handoffID = strings.TrimSpace(paneRec.StringProp("handoffId"))
		}
	}
	if handoffID == "" {
		return Result{}, errors.New("handoffId is required (pass --handoff-id, set $MABUCHII_HANDOFF_ID, or link handoffId on the pane)")
	}

	res, err := store.ConsumeHandoff(ctx, d.store, handoffID, paneID)
	if err != nil {
		return Result{}, err
	}

	var msg string
	switch {
	case res.AlreadyConsumed:
		msg = fmt.Sprintf("Handoff %s already consumed (useCount=%d)", res.HandoffID, res.UseCount)
	case res.Disposed == domain.HandoffDisposeDelete:
		msg = fmt.Sprintf("Consumed and deleted singleUse handoff %s (useCount=%d)", res.HandoffID, res.UseCount)
	case res.Disposed == domain.HandoffDisposeArchive:
		msg = fmt.Sprintf("Consumed and archived singleUse handoff %s (useCount=%d)", res.HandoffID, res.UseCount)
	default:
		msg = fmt.Sprintf("Consumed %s handoff %s (status=%s, useCount=%d)", res.UsageMode, res.HandoffID, res.Status, res.UseCount)
	}
	return Result{
		ActionID: actionID,
		Message:  msg,
		Done:     res,
	}, nil
}

func (d *Dispatcher) handoffList(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	filters := map[string]string{}
	for _, key := range []string{"status", "usageMode", "repoId", "laneId"} {
		if v := strArg(args, key); v != "" {
			filters[key] = v
		}
	}
	recs, err := d.store.List(ctx, domain.Query{
		Kind:            domain.HandoffKind,
		Filters:         filters,
		IncludeArchived: boolArg(args, "includeArchived", false),
		SortBy:          "updatedAt",
		Desc:            true,
	})
	if err != nil {
		return Result{}, err
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("%d handoff(s)", len(recs)),
		Data:     recs,
	}, nil
}

// prepareSpawnHandoff resolves `--handoff-id` or auto-creates a singleUse handoff from
// `--handoff` (text or file path) before `pane.spawn` launches a pane.
func (d *Dispatcher) prepareSpawnHandoff(ctx context.Context, args map[string]any, cwd, laneID, taskID, projectID string) (domain.Record, bool, error) {
	if hid := strArg(args, "handoffId"); hid != "" {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: domain.HandoffKind, ID: hid})
		if err != nil {
			return domain.Record{}, false, err
		}
		return rec, true, nil
	}
	raw := strArg(args, "handoff")
	if raw == "" {
		return domain.Record{}, false, nil
	}
	var (
		body string
		err  error
	)
	if cwd != "" {
		body, err = textOrFile(raw, cwd)
	} else {
		body, err = fileOrText("handoff", raw)
	}
	if err != nil {
		return domain.Record{}, false, err
	}
	sourcePaneID := d.currentStorePaneID(ctx)
	props := map[string]any{
		"title":     domain.HandoffTitleFromBody("", body),
		"body":      body,
		"usageMode": domain.HandoffUsageSingleUse,
		"status":    domain.HandoffStatusReady,
		"useCount":  0,
	}
	for _, kv := range [][2]string{
		{"sourcePaneId", sourcePaneID},
		{"laneId", laneID},
		{"taskId", taskID},
		{"projectId", projectID},
	} {
		if kv[1] != "" {
			props[kv[0]] = kv[1]
		}
	}
	rec, err := d.store.Create(ctx, domain.HandoffKind, "", props)
	if err != nil {
		return domain.Record{}, false, err
	}
	if sourcePaneID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "created_by", domain.Ref{Kind: "pane", ID: sourcePaneID}, nil)
	}
	if laneID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "for_lane", domain.Ref{Kind: "lane", ID: laneID}, nil)
	}
	if taskID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), "for_task", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	if projectID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, domain.Ref{Kind: "project", ID: projectID}, nil)
	}
	return rec, true, nil
}

// bindSpawnHandoff links a spawned pane with its delivered handoff and marks singleUse
// handoffs as claimed once delivered to the pane.
func (d *Dispatcher) bindSpawnHandoff(ctx context.Context, handoffRec, paneRec domain.Record) {
	if handoffRec.ID == "" || paneRec.ID == "" {
		return
	}
	_, _ = d.store.Relate(ctx, handoffRec.Ref(), domain.EdgeHandoffDeliveredTo, paneRec.Ref(), nil)
	if domain.IsSingleUseHandoff(handoffRec) && domain.HandoffStatus(handoffRec) == domain.HandoffStatusReady {
		_, _ = d.store.Patch(ctx, handoffRec.Ref(), map[string]any{"status": domain.HandoffStatusClaimed})
	}
}
