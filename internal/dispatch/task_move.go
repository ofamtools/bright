package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func (d *Dispatcher) dispatchTaskMoveAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	var (
		res Result
		err error
	)
	switch actionID {
	case "task.move_up":
		res, err = d.moveTaskStep(ctx, actionID, args, -1)
	case "task.move_down":
		res, err = d.moveTaskStep(ctx, actionID, args, 1)
	case "task.move_top":
		res, err = d.moveTaskEdge(ctx, actionID, args, true)
	case "task.move_bottom":
		res, err = d.moveTaskEdge(ctx, actionID, args, false)
	case "task.move_done":
		res, err = d.moveTaskToDone(ctx, actionID, args)
	case "task.move":
		res, err = d.moveTaskInTree(ctx, actionID, args)
	default:
		return Result{}, false, nil
	}
	return res, true, err
}

func (d *Dispatcher) loadActiveTasks(ctx context.Context) ([]domain.Record, map[string]domain.Record, error) {
	all, err := d.store.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return nil, nil, err
	}
	active := make([]domain.Record, 0, len(all))
	byID := make(map[string]domain.Record, len(all))
	for _, t := range all {
		if !t.BoolProp("archived") {
			active = append(active, t)
			byID[t.ID] = t
		}
	}
	return active, byID, nil
}

func normalizedParentID(t domain.Record, byID map[string]domain.Record) string {
	pid := strings.TrimSpace(t.StringProp("parentId"))
	if pid == "" || pid == t.ID {
		return ""
	}
	if _, ok := byID[pid]; !ok {
		return ""
	}
	return pid
}

func isSpacerTask(t domain.Record) bool {
	return t.BoolProp("spacer") || (strings.TrimSpace(t.StringProp("title")) == "" && strings.TrimSpace(t.StringProp("body")) == "")
}

func isTaskInDoneSection(all []domain.Record, byID map[string]domain.Record, t domain.Record) bool {
	if !strings.EqualFold(strings.TrimSpace(t.StringProp("status")), "done") {
		return false
	}
	if normalizedParentID(t, byID) != "" {
		return true
	}
	for _, node := range domain.TaskSubtreePostOrder(all, t.ID, nil) {
		if node.ID != t.ID && !isSpacerTask(node) && !strings.EqualFold(strings.TrimSpace(node.StringProp("status")), "done") {
			return false
		}
	}
	return true
}

func insertSiblingRelative(sibs []domain.Record, cur domain.Record, anchorID string, before bool) []domain.Record {
	out := make([]domain.Record, 0, len(sibs)+1)
	inserted := false
	for _, s := range sibs {
		if s.ID == cur.ID {
			continue
		}
		if s.ID == anchorID && before {
			out = append(out, cur)
			inserted = true
		}
		out = append(out, s)
		if s.ID == anchorID && !before {
			out = append(out, cur)
			inserted = true
		}
	}
	if !inserted {
		out = append(out, cur)
	}
	return out
}

func placeBeforeDoneSection(all []domain.Record, byID map[string]domain.Record, sibs []domain.Record, cur domain.Record) []domain.Record {
	active := make([]domain.Record, 0, len(sibs)+1)
	done := make([]domain.Record, 0, len(sibs))
	for _, s := range sibs {
		if s.ID == cur.ID {
			continue
		}
		if isTaskInDoneSection(all, byID, s) {
			done = append(done, s)
		} else {
			active = append(active, s)
		}
	}
	return append(append(active, cur), done...)
}

func (d *Dispatcher) saveTaskSiblingOrder(ctx context.Context, listID, parentID string, siblings []domain.Record) error {
	all, _, err := d.loadActiveTasks(ctx)
	if err != nil {
		return err
	}
	var listTasks []domain.Record
	for _, t := range all {
		if domain.TaskChecklistID(t) == listID {
			listTasks = append(listTasks, t)
		}
	}
	existing := d.store.ChecklistItemOrder(ctx, listID)
	nextOrder := domain.ApplyTaskSiblingOrder(listTasks, existing, parentID, siblings)
	return d.store.SaveChecklistItemOrder(ctx, listID, nextOrder)
}

// syncTaskChildOf leaves newParentID as the only task that taskRef is a child_of.
func (d *Dispatcher) syncTaskChildOf(ctx context.Context, taskRef domain.Ref, newParentID string) {
	newParentID = strings.TrimSpace(newParentID)
	if rels, err := d.store.Related(ctx, taskRef, "child_of"); err == nil {
		for _, r := range rels {
			if r.From == taskRef && r.To.Kind == "task" && r.To.ID != newParentID {
				_ = d.store.Unrelate(ctx, r.From, "child_of", r.To)
			}
		}
	}
	if newParentID != "" {
		_, _ = d.store.Relate(ctx, taskRef, "child_of", domain.Ref{Kind: "task", ID: newParentID}, nil)
	}
}

func (d *Dispatcher) moveTaskStep(ctx context.Context, actionID string, args map[string]any, delta int) (Result, error) {
	all, byID, err := d.loadActiveTasks(ctx)
	if err != nil {
		return Result{}, err
	}
	cur, ok := byID[strArg(args, "id")]
	if !ok {
		return Result{}, store.ErrNotFound
	}
	parentID := normalizedParentID(cur, byID)
	listID := domain.TaskChecklistID(cur)
	sibs := orderedTaskChildren(all, byID, parentID, listID, d.store.TaskOrderRanks(ctx))
	if slices.IndexFunc(sibs, func(r domain.Record) bool { return r.ID == cur.ID }) < 0 {
		return Result{}, store.ErrNotFound
	}
	anchorArg := "afterId"
	if delta < 0 {
		anchorArg = "beforeId"
	}
	var reordered []domain.Record
	if targetAnchor := strArg(args, anchorArg); targetAnchor != "" && targetAnchor != cur.ID &&
		slices.IndexFunc(sibs, func(r domain.Record) bool { return r.ID == targetAnchor }) >= 0 {
		reordered = insertSiblingRelative(sibs, cur, targetAnchor, delta < 0)
	}
	if reordered == nil {
		steps := max(1, intArg(args, "count"))
		curDone := isTaskInDoneSection(all, byID, cur)
		var sectionPos []int
		posInSection := -1
		for i, s := range sibs {
			if isTaskInDoneSection(all, byID, s) == curDone {
				if s.ID == cur.ID {
					posInSection = len(sectionPos)
				}
				sectionPos = append(sectionPos, i)
			}
		}
		edgeMsg := "Already at top of list"
		if delta > 0 {
			edgeMsg = "Already at bottom of list"
		}
		if posInSection < 0 || len(sectionPos) <= 1 {
			return Result{ActionID: actionID, Message: edgeMsg, Done: cur}, nil
		}
		nextPos := max(0, min(len(sectionPos)-1, posInSection+delta*steps))
		if nextPos == posInSection {
			return Result{ActionID: actionID, Message: edgeMsg, Done: cur}, nil
		}
		reordered = insertSiblingRelative(sibs, cur, sibs[sectionPos[nextPos]].ID, delta < 0)
	}
	if err := d.saveTaskSiblingOrder(ctx, listID, parentID, reordered); err != nil {
		return Result{}, err
	}
	fresh, _ := d.store.Get(ctx, cur.Ref())
	dir := "up"
	if delta > 0 {
		dir = "down"
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Moved %s %s", fresh.Title(), dir), Done: fresh}, nil
}

func (d *Dispatcher) moveTaskEdge(ctx context.Context, actionID string, args map[string]any, toTop bool) (Result, error) {
	all, byID, err := d.loadActiveTasks(ctx)
	if err != nil {
		return Result{}, err
	}
	cur, ok := byID[strArg(args, "id")]
	if !ok {
		return Result{}, store.ErrNotFound
	}
	parentID := normalizedParentID(cur, byID)
	listID := domain.TaskChecklistID(cur)
	sibs := orderedTaskChildren(all, byID, parentID, listID, d.store.TaskOrderRanks(ctx))
	var reordered []domain.Record
	where := "to bottom (before done)"
	if toTop {
		where = "to top"
		reordered = make([]domain.Record, 0, len(sibs))
		reordered = append(reordered, cur)
		for _, s := range sibs {
			if s.ID != cur.ID {
				reordered = append(reordered, s)
			}
		}
	} else {
		reordered = placeBeforeDoneSection(all, byID, sibs, cur)
	}
	if err := d.saveTaskSiblingOrder(ctx, listID, parentID, reordered); err != nil {
		return Result{}, err
	}
	fresh, _ := d.store.Get(ctx, cur.Ref())
	return Result{ActionID: actionID, Message: fmt.Sprintf("Moved %s %s", fresh.Title(), where), Done: fresh}, nil
}

func (d *Dispatcher) moveTaskToDone(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	id := strArg(args, "id")
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
	if err != nil {
		return Result{}, err
	}
	updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", "done")
	if err != nil {
		return Result{}, err
	}
	cascaded := 0
	if boolArg(args, "cascadeSubtasks", true) {
		cascaded = d.cascadeTaskDone(ctx, id)
	}
	if all, byID, lerr := d.loadActiveTasks(ctx); lerr == nil {
		if freshCur, ok := byID[id]; ok {
			parentID := normalizedParentID(freshCur, byID)
			listID := domain.TaskChecklistID(freshCur)
			sibs := orderedTaskChildren(all, byID, parentID, listID, d.store.TaskOrderRanks(ctx))
			_ = d.saveTaskSiblingOrder(ctx, listID, parentID, placeBeforeDoneSection(all, byID, sibs, freshCur))
			if f, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
				updated = f
			}
		}
	}
	msg := fmt.Sprintf("Moved %s to Done", updated.Title())
	if cascaded > 0 {
		msg = fmt.Sprintf("Moved %s to Done (+%d subtask(s))", updated.Title(), cascaded)
	}
	return Result{ActionID: actionID, Message: msg, Done: updated}, nil
}

func (d *Dispatcher) moveTaskInTree(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	id, position := strArg(args, "id"), strings.ToLower(strings.TrimSpace(strArg(args, "position")))
	parentID, toRoot := strings.TrimSpace(strArg(args, "parentId")), boolArg(args, "toRoot", false)
	beforeID, afterID := strings.TrimSpace(strArg(args, "beforeId")), strings.TrimSpace(strArg(args, "afterId"))
	if id == "" || (position == "" && parentID == "" && !toRoot && beforeID == "" && afterID == "") {
		return Result{ActionID: actionID, Message: "Open task move picker", UIEffect: actionID, Meta: args}, nil
	}
	switch position {
	case "":
	case "up":
		return d.moveTaskStep(ctx, "task.move_up", args, -1)
	case "down":
		return d.moveTaskStep(ctx, "task.move_down", args, 1)
	case "top":
		return d.moveTaskEdge(ctx, "task.move_top", args, true)
	case "bottom":
		return d.moveTaskEdge(ctx, "task.move_bottom", args, false)
	case "done":
		return d.moveTaskToDone(ctx, "task.move_done", args)
	default:
		return Result{}, fmt.Errorf("unknown position %q: use up, down, top, bottom or done", position)
	}

	all, byID, err := d.loadActiveTasks(ctx)
	if err != nil {
		return Result{}, err
	}
	cur, ok := byID[id]
	if !ok {
		return Result{}, store.ErrNotFound
	}
	descendants := domain.TaskDescendantSet(all, cur.ID)
	targetParent, anchorID, insertBefore := parentID, "", false
	if beforeID != "" || afterID != "" {
		insertBefore = beforeID != ""
		anchorID = afterID
		if insertBefore {
			anchorID = beforeID
		}
		anchor, exists := byID[anchorID]
		if !exists {
			return Result{}, fmt.Errorf("target task %q not found", anchorID)
		}
		if anchorID == cur.ID || descendants[anchorID] {
			return Result{}, errors.New("cannot move a task relative to itself or its own subtask")
		}
		targetParent = normalizedParentID(anchor, byID)
	} else if toRoot {
		targetParent = ""
	}
	if targetParent != "" {
		if targetParent == cur.ID || descendants[targetParent] {
			return Result{}, errors.New("cannot move a task under itself or one of its own subtasks")
		}
		if _, exists := byID[targetParent]; !exists {
			return Result{}, fmt.Errorf("target parent task %q not found", targetParent)
		}
	}

	newLevel := 1
	if targetParent != "" {
		newLevel = max(1, byID[targetParent].IntProp("level")) + 1
	}
	deltaLevel := newLevel - max(1, cur.IntProp("level"))

	listID := domain.TaskChecklistID(cur)
	destKids := orderedTaskChildren(all, byID, targetParent, listID, d.store.TaskOrderRanks(ctx))
	updated, err := d.store.Patch(ctx, cur.Ref(), map[string]any{"parentId": targetParent, "level": newLevel})
	if err != nil {
		return Result{}, err
	}
	var reordered []domain.Record
	if anchorID != "" {
		reordered = insertSiblingRelative(destKids, updated, anchorID, insertBefore)
	} else {
		reordered = placeBeforeDoneSection(all, byID, destKids, updated)
	}
	if err := d.saveTaskSiblingOrder(ctx, listID, targetParent, reordered); err != nil {
		return Result{}, err
	}
	d.syncTaskChildOf(ctx, cur.Ref(), targetParent)
	if deltaLevel != 0 {
		shiftDescendantLevels(ctx, d.store, cur.ID, deltaLevel)
	}
	if targetParent == "" {
		return Result{ActionID: actionID, Message: fmt.Sprintf("Moved %s to top level", updated.Title()), Done: updated}, nil
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Moved %s under %s", updated.Title(), byID[targetParent].Title()), Done: updated}, nil
}

func (d *Dispatcher) taskCascadeArchiveEnabled(ctx context.Context) bool {
	return settingBool(ctx, d.store, "task.cascade_archive", true)
}

func (d *Dispatcher) collectTaskArchivePostOrder(ctx context.Context, rootID string) []domain.Record {
	active, _, err := d.loadActiveTasks(ctx)
	if err != nil || len(active) == 0 {
		return nil
	}
	return domain.TaskSubtreePostOrder(active, rootID, nil)
}

func (d *Dispatcher) ensureTaskInScope(ctx context.Context, rec domain.Record, scopeID string) domain.Record {
	scopeID = strings.TrimSpace(scopeID)
	if scopeID == "" {
		return rec
	}
	scopeRec, err := d.store.Get(ctx, domain.Ref{Kind: "scope", ID: scopeID})
	if err != nil || scopeRec.BoolProp("archived") {
		return rec
	}
	spec := domain.ParseScope(scopeRec)
	spec.Active = true
	if spec.IsEmpty() {
		return rec
	}
	_, byID, lerr := d.loadActiveTasks(ctx)
	if lerr != nil {
		return rec
	}
	visited := map[string]bool{}
	for curID := rec.ID; curID != "" && !visited[curID]; {
		visited[curID] = true
		curRec, ok := byID[curID]
		if !ok {
			if curID != rec.ID {
				break
			}
			curRec = rec
		}
		var linkedProjs []string
		if rels, rerr := d.store.Related(ctx, curRec.Ref(), "in_project"); rerr == nil {
			for _, r := range rels {
				if r.To.Kind == "project" && r.To.ID != "" {
					linkedProjs = append(linkedProjs, r.To.ID)
				}
			}
		}
		if domain.ScopeMatchesRecord(spec, curRec, linkedProjs, nil) {
			return rec
		}
		curID = normalizedParentID(curRec, byID)
	}

	patch := map[string]any{}
	if len(spec.ProjectIDs) > 0 && !slices.Contains(spec.ProjectIDs, strings.TrimSpace(rec.StringProp("projectId"))) {
		patch["projectId"] = spec.ProjectIDs[0]
		_, _ = d.store.Relate(ctx, rec.Ref(), "in_project", domain.Ref{Kind: "project", ID: spec.ProjectIDs[0]}, nil)
	}
	if len(spec.Tags) > 0 {
		tags := append([]string(nil), rec.Tags()...)
		if strings.EqualFold(spec.TagMatch, domain.ScopeTagMatchAll) {
			for _, tg := range spec.Tags {
				if !slices.Contains(tags, tg) {
					tags = append(tags, tg)
				}
			}
		} else if !slices.ContainsFunc(spec.Tags, func(tg string) bool { return slices.Contains(tags, tg) }) {
			tags = append(tags, spec.Tags[0])
		}
		patch["tags"] = tags
	}
	if len(patch) > 0 {
		if stamped, perr := d.store.Patch(ctx, rec.Ref(), patch); perr == nil {
			rec = stamped
		}
	}
	if len(spec.TaskIDs) > 0 && len(spec.ProjectIDs) == 0 && len(spec.Tags) == 0 && !slices.Contains(spec.TaskIDs, rec.ID) {
		_, _ = d.store.Patch(ctx, scopeRec.Ref(), map[string]any{"taskIds": append(append([]string(nil), spec.TaskIDs...), rec.ID)})
		_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, rec.Ref(), nil)
	}
	return rec
}
