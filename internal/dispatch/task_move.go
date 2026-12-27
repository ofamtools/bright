package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

func (d *Dispatcher) dispatchTaskMoveAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "task.move_up":
		res, err := d.moveTaskStep(ctx, actionID, args, -1)
		return res, true, err
	case "task.move_down":
		res, err := d.moveTaskStep(ctx, actionID, args, 1)
		return res, true, err
	case "task.move_top":
		res, err := d.moveTaskEdge(ctx, actionID, args, true)
		return res, true, err
	case "task.move_bottom":
		res, err := d.moveTaskEdge(ctx, actionID, args, false)
		return res, true, err
	case "task.move_done":
		res, err := d.moveTaskToDone(ctx, actionID, args)
		return res, true, err
	case "task.move":
		res, err := d.moveTaskInTree(ctx, actionID, args)
		return res, true, err
	default:
		return Result{}, false, nil
	}
}

func (d *Dispatcher) loadActiveTasks(ctx context.Context) ([]domain.Record, map[string]domain.Record, error) {
	all, err := d.store.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return nil, nil, err
	}
	active := make([]domain.Record, 0, len(all))
	byID := make(map[string]domain.Record, len(all))
	for _, t := range all {
		if t.BoolProp("archived") {
			continue
		}
		active = append(active, t)
		byID[t.ID] = t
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
	post := domain.TaskSubtreePostOrder(all, t.ID, nil)
	for _, node := range post {
		if node.ID == t.ID {
			continue
		}
		if isSpacerTask(node) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(node.StringProp("status")), "done") {
			return false
		}
	}
	return true
}

func (d *Dispatcher) reindexTaskSiblings(ctx context.Context, siblings []domain.Record) error {
	for i, sib := range siblings {
		ord := (i + 1) * 10
		if sib.IntProp("order") != ord {
			if _, err := d.store.SetProperty(ctx, sib.Ref(), "order", ord); err != nil {
				return err
			}
		}
	}
	return nil
}

// syncTaskChildOf leaves newParentID as the only task that taskRef is a child_of. It also
// removes edges to earlier parents that a parentId change left behind.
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
	id := strArg(args, "id")
	all, byID, err := d.loadActiveTasks(ctx)
	if err != nil {
		return Result{}, err
	}
	cur, ok := byID[id]
	if !ok {
		return Result{}, store.ErrNotFound
	}
	curParent := normalizedParentID(cur, byID)
	sibs := orderedTaskChildren(all, byID, curParent)
	curIdx := slices.IndexFunc(sibs, func(r domain.Record) bool { return r.ID == cur.ID })
	if curIdx < 0 {
		return Result{}, store.ErrNotFound
	}

	targetAnchor := ""
	if delta < 0 {
		targetAnchor = strArg(args, "beforeId")
	} else {
		targetAnchor = strArg(args, "afterId")
	}

	var reordered []domain.Record
	if targetAnchor != "" && targetAnchor != cur.ID {
		anchorIdx := slices.IndexFunc(sibs, func(r domain.Record) bool { return r.ID == targetAnchor })
		if anchorIdx >= 0 {
			reordered = make([]domain.Record, 0, len(sibs))
			for _, s := range sibs {
				if s.ID == cur.ID {
					continue
				}
				if s.ID == targetAnchor && delta < 0 {
					reordered = append(reordered, cur)
				}
				reordered = append(reordered, s)
				if s.ID == targetAnchor && delta > 0 {
					reordered = append(reordered, cur)
				}
			}
		}
	}

	if reordered == nil {
		steps := intArg(args, "count")
		if steps < 1 {
			steps = 1
		}
		curDone := isTaskInDoneSection(all, byID, cur)
		// Collect indices of siblings in the same active/done section so shoving stays
		// cleanly inside the active list (above Done) or inside Done.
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
		if posInSection < 0 || len(sectionPos) <= 1 {
			msg := "Already at top of list"
			if delta > 0 {
				msg = "Already at bottom of list"
			}
			return Result{ActionID: actionID, Message: msg, Done: cur}, nil
		}
		nextSectionPos := posInSection + delta*steps
		if nextSectionPos < 0 {
			nextSectionPos = 0
		}
		if nextSectionPos >= len(sectionPos) {
			nextSectionPos = len(sectionPos) - 1
		}
		if nextSectionPos == posInSection {
			msg := "Already at top of list"
			if delta > 0 {
				msg = "Already at bottom of list"
			}
			return Result{ActionID: actionID, Message: msg, Done: cur}, nil
		}
		anchorID := sibs[sectionPos[nextSectionPos]].ID
		reordered = make([]domain.Record, 0, len(sibs))
		for _, s := range sibs {
			if s.ID == cur.ID {
				continue
			}
			if s.ID == anchorID && delta < 0 {
				reordered = append(reordered, cur)
			}
			reordered = append(reordered, s)
			if s.ID == anchorID && delta > 0 {
				reordered = append(reordered, cur)
			}
		}
	}

	if err := d.reindexTaskSiblings(ctx, reordered); err != nil {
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
	id := strArg(args, "id")
	all, byID, err := d.loadActiveTasks(ctx)
	if err != nil {
		return Result{}, err
	}
	cur, ok := byID[id]
	if !ok {
		return Result{}, store.ErrNotFound
	}
	curParent := normalizedParentID(cur, byID)
	sibs := orderedTaskChildren(all, byID, curParent)

	var reordered []domain.Record
	if toTop {
		reordered = make([]domain.Record, 0, len(sibs))
		reordered = append(reordered, cur)
		for _, s := range sibs {
			if s.ID != cur.ID {
				reordered = append(reordered, s)
			}
		}
	} else {
		// Move to bottom of active siblings, immediately BEFORE the Done list.
		activeSibs := make([]domain.Record, 0, len(sibs))
		doneSibs := make([]domain.Record, 0, len(sibs))
		for _, s := range sibs {
			if s.ID == cur.ID {
				continue
			}
			if isTaskInDoneSection(all, byID, s) {
				doneSibs = append(doneSibs, s)
			} else {
				activeSibs = append(activeSibs, s)
			}
		}
		reordered = make([]domain.Record, 0, len(sibs))
		reordered = append(reordered, activeSibs...)
		reordered = append(reordered, cur)
		reordered = append(reordered, doneSibs...)
	}

	if err := d.reindexTaskSiblings(ctx, reordered); err != nil {
		return Result{}, err
	}
	fresh, _ := d.store.Get(ctx, cur.Ref())
	where := "to bottom (before done)"
	if toTop {
		where = "to top"
	}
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
	// Reorder cur right after all remaining active siblings (at the top of the Done
	// section) so it sits cleanly in Done both with and without ui.tasks_done_bottom.
	if all, byID, lerr := d.loadActiveTasks(ctx); lerr == nil {
		if freshCur, ok := byID[id]; ok {
			curParent := normalizedParentID(freshCur, byID)
			sibs := orderedTaskChildren(all, byID, curParent)
			activeSibs := make([]domain.Record, 0, len(sibs))
			doneSibs := make([]domain.Record, 0, len(sibs))
			for _, s := range sibs {
				if s.ID == freshCur.ID {
					continue
				}
				if isTaskInDoneSection(all, byID, s) {
					doneSibs = append(doneSibs, s)
				} else {
					activeSibs = append(activeSibs, s)
				}
			}
			reordered := make([]domain.Record, 0, len(sibs))
			reordered = append(reordered, activeSibs...)
			reordered = append(reordered, freshCur)
			reordered = append(reordered, doneSibs...)
			_ = d.reindexTaskSiblings(ctx, reordered)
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
	id := strArg(args, "id")
	position := strings.ToLower(strings.TrimSpace(strArg(args, "position")))
	parentID := strings.TrimSpace(strArg(args, "parentId"))
	toRoot := boolArg(args, "toRoot", false)
	beforeID := strings.TrimSpace(strArg(args, "beforeId"))
	afterID := strings.TrimSpace(strArg(args, "afterId"))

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

	targetParent := parentID
	anchorID := ""
	insertBefore := false
	if beforeID != "" {
		anchor, exists := byID[beforeID]
		if !exists {
			return Result{}, fmt.Errorf("target task %q not found", beforeID)
		}
		if beforeID == cur.ID || descendants[beforeID] {
			return Result{}, errors.New("cannot move a task relative to itself or its own subtask")
		}
		targetParent = normalizedParentID(anchor, byID)
		anchorID = beforeID
		insertBefore = true
	} else if afterID != "" {
		anchor, exists := byID[afterID]
		if !exists {
			return Result{}, fmt.Errorf("target task %q not found", afterID)
		}
		if afterID == cur.ID || descendants[afterID] {
			return Result{}, errors.New("cannot move a task relative to itself or its own subtask")
		}
		targetParent = normalizedParentID(anchor, byID)
		anchorID = afterID
		insertBefore = false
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
		pLvl := byID[targetParent].IntProp("level")
		if pLvl < 1 {
			pLvl = 1
		}
		newLevel = pLvl + 1
	}
	oldLevel := cur.IntProp("level")
	if oldLevel < 1 {
		oldLevel = 1
	}
	deltaLevel := newLevel - oldLevel

	// Build destination sibling order with cur placed cleanly at anchor (or end of
	// active children before done children when reparenting without an anchor).
	destKids := orderedTaskChildren(all, byID, targetParent)
	var reordered []domain.Record
	if anchorID != "" {
		reordered = make([]domain.Record, 0, len(destKids)+1)
		inserted := false
		for _, k := range destKids {
			if k.ID == cur.ID {
				continue
			}
			if k.ID == anchorID && insertBefore {
				reordered = append(reordered, cur)
				inserted = true
			}
			reordered = append(reordered, k)
			if k.ID == anchorID && !insertBefore {
				reordered = append(reordered, cur)
				inserted = true
			}
		}
		if !inserted {
			reordered = append(reordered, cur)
		}
	} else {
		activeKids := make([]domain.Record, 0, len(destKids)+1)
		doneKids := make([]domain.Record, 0, len(destKids))
		for _, k := range destKids {
			if k.ID == cur.ID {
				continue
			}
			if isTaskInDoneSection(all, byID, k) {
				doneKids = append(doneKids, k)
			} else {
				activeKids = append(activeKids, k)
			}
		}
		reordered = make([]domain.Record, 0, len(destKids)+1)
		reordered = append(reordered, activeKids...)
		reordered = append(reordered, cur)
		reordered = append(reordered, doneKids...)
	}

	curOrder := 10
	for i, k := range reordered {
		ord := (i + 1) * 10
		if k.ID == cur.ID {
			curOrder = ord
		} else if k.IntProp("order") != ord {
			_, _ = d.store.SetProperty(ctx, k.Ref(), "order", ord)
		}
	}

	updated, err := d.store.Patch(ctx, cur.Ref(), map[string]any{
		"parentId": targetParent,
		"level":    newLevel,
		"order":    curOrder,
	})
	if err != nil {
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
	s, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "task.cascade_archive"})
	if err != nil {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(s.StringProp("value")))
	return v != "false" && v != "0" && v != "no" && v != "off"
}

// collectTaskArchivePostOrder returns the active subtree rooted at rootID in
// bottom-up post-order (deepest subtasks first, rootID last). It follows only
// `parentId`, like the tree on screen and the count in the confirmation: a `child_of`
// edge may be left over from an earlier parent.
func (d *Dispatcher) collectTaskArchivePostOrder(ctx context.Context, rootID string) []domain.Record {
	active, _, err := d.loadActiveTasks(ctx)
	if err != nil || len(active) == 0 {
		return nil
	}
	return domain.TaskSubtreePostOrder(active, rootID, nil)
}

// ensureTaskInScope stamps active scope membership onto task when outdenting
// detached it from a parent that previously granted scope membership (mirroring
// Today mode's outdent retention).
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

	all, byID, lerr := d.loadActiveTasks(ctx)
	if lerr != nil {
		return rec
	}
	_ = all
	// Check if rec or any remaining ancestor already matches spec.
	matchesAny := false
	visited := map[string]bool{}
	for curID := rec.ID; curID != "" && !visited[curID]; {
		visited[curID] = true
		curRec, ok := byID[curID]
		if !ok {
			if curID == rec.ID {
				curRec = rec
			} else {
				break
			}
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
			matchesAny = true
			break
		}
		curID = normalizedParentID(curRec, byID)
	}
	if matchesAny {
		return rec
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
		} else {
			hasAny := false
			for _, tg := range spec.Tags {
				if slices.Contains(tags, tg) {
					hasAny = true
					break
				}
			}
			if !hasAny {
				tags = append(tags, spec.Tags[0])
			}
		}
		patch["tags"] = tags
	}
	if len(patch) > 0 {
		if stamped, perr := d.store.Patch(ctx, rec.Ref(), patch); perr == nil {
			rec = stamped
		}
	}
	if len(spec.TaskIDs) > 0 && len(spec.ProjectIDs) == 0 && len(spec.Tags) == 0 && !slices.Contains(spec.TaskIDs, rec.ID) {
		nextIDs := append(append([]string(nil), spec.TaskIDs...), rec.ID)
		_, _ = d.store.Patch(ctx, scopeRec.Ref(), map[string]any{"taskIds": nextIDs})
		_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, rec.Ref(), nil)
	}
	return rec
}
