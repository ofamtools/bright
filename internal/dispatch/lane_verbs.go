package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"

	"bright/internal/domain"
)

const EdgeClaims = "claims"

// DispatchLaneVerb handles the ergonomic lane.* convenience verbs:
//   - lane.create  — create a lane, defaulting orchestratorPaneId from $BRIGHT_PANE_ID, wiring task & pane links
//   - lane.sublane — create a child lane inheriting taskId, orchestratorPaneId, wave, and feature from parentId
//   - lane.claim   — claim a lane for paneId (default $BRIGHT_PANE_ID), wiring lane.paneId + pane.laneId + claims relation
//   - lane.status  — update laneStatus and optional summary
//   - lane.attach  — relate a dossier document (docId or ref) to the lane via edge (default "plan")
func (d *Dispatcher) DispatchLaneVerb(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if d.store == nil {
		return Result{}, fmt.Errorf("%s: store is nil", actionID)
	}
	if args == nil {
		args = map[string]any{}
	}
	switch actionID {
	case "lane.create":
		return d.execLaneCreate(ctx, actionID, args)
	case "lane.sublane":
		return d.execLaneSublane(ctx, actionID, args)
	case "lane.claim":
		return d.execLaneClaim(ctx, actionID, args)
	case "lane.status":
		return d.execLaneStatus(ctx, actionID, args)
	case "lane.attach":
		return d.execLaneAttach(ctx, actionID, args)
	case "lane.archive_finished":
		return d.execLaneArchiveFinished(ctx, actionID, args)
	default:
		return Result{}, fmt.Errorf("unknown lane verb %q", actionID)
	}
}

func (d *Dispatcher) defaultCallerPaneID(ctx context.Context) string {
	if pid := d.currentStorePaneID(ctx); pid != "" {
		return pid
	}
	return strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID"))
}

func (d *Dispatcher) execLaneCreate(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	title := strArg(args, "title")
	if title == "" {
		return Result{}, fmt.Errorf("lane.create requires --title")
	}
	id := strArg(args, "id")
	props := jsonMapArg(args, "props")
	props["title"] = title

	status := cmp.Or(strArg(args, "laneStatus"), strArg(args, "status"), fmt.Sprint(zeroIfNil(props["laneStatus"])))
	if strings.TrimSpace(status) == "" {
		status = "planned"
	}
	props["laneStatus"] = status

	for _, key := range []string{"taskId", "parentId", "paneId", "orchestratorPaneId", "worktreeId", "branch", "wave", "feature", "summary"} {
		if val := strArg(args, key); val != "" {
			props[key] = val
		}
	}
	if strings.TrimSpace(domain.FormatValue(props["orchestratorPaneId"])) == "" {
		if pid := d.defaultCallerPaneID(ctx); pid != "" {
			props["orchestratorPaneId"] = pid
		}
	}

	rec, err := d.store.Create(ctx, "lane", id, props)
	if err != nil {
		return Result{}, err
	}

	var parentRefs []domain.Ref
	if taskID := strings.TrimSpace(rec.StringProp("taskId")); taskID != "" {
		taskRef := domain.Ref{Kind: "task", ID: taskID}
		_, _ = d.store.Relate(ctx, rec.Ref(), "tracks", taskRef, nil)
		parentRefs = append(parentRefs, taskRef)
	}
	if parentID := strings.TrimSpace(rec.StringProp("parentId")); parentID != "" {
		parentRef := domain.Ref{Kind: "lane", ID: parentID}
		_, _ = d.store.Relate(ctx, rec.Ref(), EdgeChildOf, parentRef, nil)
		parentRefs = append(parentRefs, parentRef)
	}

	var explicitProjs []string
	if projID := strArg(args, "projectId"); projID != "" {
		explicitProjs = append(explicitProjs, projID)
	}
	d.applyInheritedProjects(ctx, rec, explicitProjs, parentRefs...)
	if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
		rec = fresh
	}

	rec = d.syncLanePaneGraph(ctx, rec)
	warnings := d.laneSoftWarnings(ctx, rec, true, "")
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Created %s", rec.Ref()),
		Data:     rec,
		Warnings: warnings,
	}, nil
}

func (d *Dispatcher) execLaneSublane(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	parentID := cmp.Or(strArg(args, "parentId"), strArg(args, "parent"))
	if parentID == "" {
		return Result{}, fmt.Errorf("lane.sublane requires --parent-id")
	}
	title := strArg(args, "title")
	if title == "" {
		return Result{}, fmt.Errorf("lane.sublane requires --title")
	}

	parentRec, err := d.store.Get(ctx, domain.Ref{Kind: "lane", ID: parentID})
	if err != nil {
		return Result{}, fmt.Errorf("lane.sublane load parent lane:%s: %w", parentID, err)
	}

	childArgs := make(map[string]any, len(args)+6)
	for k, v := range args {
		childArgs[k] = v
	}
	childArgs["parentId"] = parentRec.ID
	childArgs["title"] = title
	for _, inheritKey := range []string{"taskId", "orchestratorPaneId", "wave", "feature"} {
		if strArg(childArgs, inheritKey) == "" {
			if pv := strings.TrimSpace(parentRec.StringProp(inheritKey)); pv != "" {
				childArgs[inheritKey] = pv
			}
		}
	}

	res, err := d.execLaneCreate(ctx, actionID, childArgs)
	if err != nil {
		return Result{}, err
	}
	if rec, ok := res.Data.(domain.Record); ok {
		res.Message = fmt.Sprintf("Created sublane %s under %s", rec.Ref(), parentRec.Ref())
	}
	return res, nil
}

func (d *Dispatcher) execLaneClaim(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	laneID := cmp.Or(strArg(args, "id"), strArg(args, "laneId"))
	if laneID == "" {
		return Result{}, fmt.Errorf("lane.claim requires --id")
	}
	paneID := cmp.Or(strArg(args, "paneId"), d.defaultCallerPaneID(ctx))
	if paneID == "" {
		return Result{}, fmt.Errorf("lane.claim requires --pane-id (or $BRIGHT_PANE_ID)")
	}

	laneRef := domain.Ref{Kind: "lane", ID: laneID}
	if _, err := d.store.Get(ctx, laneRef); err != nil {
		return Result{}, fmt.Errorf("lane.claim load %s: %w", laneRef, err)
	}

	patch := map[string]any{"paneId": paneID}
	if st := cmp.Or(strArg(args, "laneStatus"), strArg(args, "status")); st != "" {
		patch["laneStatus"] = st
	}
	laneRec, err := d.store.Patch(ctx, laneRef, patch)
	if err != nil {
		return Result{}, err
	}

	paneRef := domain.Ref{Kind: "pane", ID: paneID}
	if _, perr := d.store.Get(ctx, paneRef); perr == nil {
		_, _ = d.store.Patch(ctx, paneRef, map[string]any{"laneId": laneID})
	}
	_, _ = d.store.Relate(ctx, paneRef, EdgeClaims, laneRef, nil)

	laneRec = d.syncLanePaneGraph(ctx, laneRec)
	warnings := d.laneSoftWarnings(ctx, laneRec, false, "paneId")
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Claimed %s for %s", laneRef, paneRef),
		Data:     laneRec,
		Warnings: warnings,
	}, nil
}

func (d *Dispatcher) execLaneStatus(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	laneID := cmp.Or(strArg(args, "id"), strArg(args, "laneId"))
	if laneID == "" {
		return Result{}, fmt.Errorf("lane.status requires --id")
	}
	status := cmp.Or(strArg(args, "laneStatus"), strArg(args, "status"))
	if status == "" {
		return Result{}, fmt.Errorf("lane.status requires --status (or --lane-status)")
	}

	laneRef := domain.Ref{Kind: "lane", ID: laneID}
	if _, err := d.store.Get(ctx, laneRef); err != nil {
		return Result{}, fmt.Errorf("lane.status load %s: %w", laneRef, err)
	}

	patch := map[string]any{"laneStatus": status}
	if summary := strArg(args, "summary"); summary != "" {
		patch["summary"] = summary
	}
	updated, err := d.store.Patch(ctx, laneRef, patch)
	if err != nil {
		return Result{}, err
	}
	warnings := d.laneSoftWarnings(ctx, updated, false, "laneStatus")
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Updated %s -> %s", laneRef, status),
		Data:     updated,
		Warnings: warnings,
	}, nil
}

func (d *Dispatcher) execLaneAttach(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	laneID := cmp.Or(strArg(args, "id"), strArg(args, "laneId"))
	if laneID == "" {
		return Result{}, fmt.Errorf("lane.attach requires --id")
	}
	laneRef := domain.Ref{Kind: "lane", ID: laneID}
	if _, err := d.store.Get(ctx, laneRef); err != nil {
		return Result{}, fmt.Errorf("lane.attach load %s: %w", laneRef, err)
	}

	targetRef, ok := parseLaneAttachTarget(args)
	if !ok {
		return Result{}, fmt.Errorf("lane.attach requires --doc-id or --ref")
	}
	edge := cmp.Or(strArg(args, "edge"), "plan")

	rel, err := d.store.Relate(ctx, laneRef, edge, targetRef, nil)
	if err != nil {
		return Result{}, err
	}
	if targetRef.Kind == "document" {
		if docRec, derr := d.store.Get(ctx, targetRef); derr == nil {
			if strings.TrimSpace(docRec.StringProp("laneId")) == "" {
				_, _ = d.store.Patch(ctx, targetRef, map[string]any{"laneId": laneID})
			}
		}
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Attached %s to %s via %s", targetRef, laneRef, edge),
		Data:     rel,
	}, nil
}

func parseLaneAttachTarget(args map[string]any) (domain.Ref, bool) {
	if docID := strArg(args, "docId"); docID != "" {
		if k, id, hasColon := strings.Cut(docID, ":"); hasColon && strings.TrimSpace(k) != "" && strings.TrimSpace(id) != "" {
			return domain.Ref{Kind: strings.TrimSpace(k), ID: strings.TrimSpace(id)}, true
		}
		return domain.Ref{Kind: "document", ID: docID}, true
	}
	if rawRef := strArg(args, "ref"); rawRef != "" {
		if k, id, hasColon := strings.Cut(rawRef, ":"); hasColon && strings.TrimSpace(k) != "" && strings.TrimSpace(id) != "" {
			return domain.Ref{Kind: strings.TrimSpace(k), ID: strings.TrimSpace(id)}, true
		}
		return domain.Ref{Kind: "document", ID: rawRef}, true
	}
	if toKind, toID := strArg(args, "toKind"), strArg(args, "toId"); toKind != "" && toID != "" {
		return domain.Ref{Kind: toKind, ID: toID}, true
	}
	return domain.Ref{}, false
}

func zeroIfNil(v any) any {
	if v == nil {
		return ""
	}
	return v
}
