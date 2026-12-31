package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
	"ofam.dev/mabuchii/internal/workers"
)

func (d *Dispatcher) dispatchTaskAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	if res, handled, err := d.dispatchTaskMoveAction(ctx, actionID, args); handled {
		return res, true, err
	}
	switch actionID {
	case "task.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		rec, err := d.createTaskRecord(ctx, strArg(args, "parentId"), false, args)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created task %s", rec.ID), Done: rec}, true, nil

	case "task.cycle_status":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		states := d.taskListStates(ctx, rec)
		nextState := domain.NextListState(states, rec.StringProp("status"))
		next := nextState.Name
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", next)
		if err != nil {
			return Result{}, true, err
		}
		if nextState.Terminal && d.taskCascadeDoneEnabled(ctx) {
			if n := d.cascadeTaskTerminal(ctx, id, next); n > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> %s (+%d subtask(s))", id, next, n), Done: updated}, true, nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> %s", id, next), Done: updated}, true, nil

	case "task.pick_status":
		id := strArg(args, "id")
		status := strArg(args, "status")
		if id == "" || status == "" {
			meta := maps.Clone(args)
			if id != "" {
				if rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id}); err == nil {
					if meta == nil {
						meta = map[string]any{}
					}
					meta["states"] = d.taskListStates(ctx, rec)
				}
			}
			return Result{ActionID: actionID, Message: "Open status picker", UIEffect: actionID, Meta: meta}, true, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		states := d.taskListStates(ctx, rec)
		if matched, ok := domain.FindListState(states, status); ok {
			status = matched.Name
		}
		if domain.IsTerminalState(states, status) && d.taskCascadeDoneEnabled(ctx) {
			res, err := d.Execute(ctx, "task.complete", map[string]any{"id": id, "status": status, "cascadeSubtasks": true})
			return res, true, err
		}
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", status)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", updated.Title(), status), Done: updated}, true, nil

	case "checklist_item.cycle_state":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "checklist_item", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		states := d.checklistItemStates(ctx, rec)
		delta := intArg(args, "delta")
		if delta == 0 {
			delta = 1
		}
		cur := strings.TrimSpace(rec.StringProp("state"))
		if cur == "" && len(states) > 0 {
			cur = states[0].Name
		}
		next := stepListState(states, cur, delta).Name
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "state", next)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", cmp.Or(strings.TrimSpace(updated.Title()), updated.ID), next), Done: updated}, true, nil

	case "checklist_item.pick_state":
		id := strArg(args, "id")
		state := strArg(args, "state")
		if id == "" || state == "" {
			meta := maps.Clone(args)
			if id != "" {
				if rec, err := d.store.Get(ctx, domain.Ref{Kind: "checklist_item", ID: id}); err == nil {
					if meta == nil {
						meta = map[string]any{}
					}
					meta["states"] = d.checklistItemStates(ctx, rec)
				}
			}
			return Result{ActionID: actionID, Message: "Open state picker", UIEffect: actionID, Meta: meta}, true, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "checklist_item", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		states := d.checklistItemStates(ctx, rec)
		if matched, ok := domain.FindListState(states, state); ok {
			state = matched.Name
		}
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "state", state)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", cmp.Or(strings.TrimSpace(updated.Title()), updated.ID), state), Done: updated}, true, nil

	case "task.complete":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		states := d.taskListStates(ctx, rec)
		doneStatus := terminalStateName(states)
		if explicit := strArg(args, "status"); explicit != "" {
			doneStatus = explicit
		}
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", doneStatus)
		if err != nil {
			return Result{}, true, err
		}
		cascaded := 0
		if boolArg(args, "cascadeSubtasks", true) {
			cascaded = d.cascadeTaskTerminal(ctx, id, doneStatus)
		}
		msg := fmt.Sprintf("Completed %s", updated.Title())
		if cascaded > 0 {
			msg = fmt.Sprintf("Completed %s (+%d subtask(s))", updated.Title(), cascaded)
		}
		return Result{ActionID: actionID, Message: msg, Done: updated}, true, nil

	case "task.tree":
		id := strArg(args, "id")
		tree, err := d.store.TaskTree(ctx, id)
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Task tree for %s (%d items)", id, len(tree)),
			Data:     map[string]any{"tasks": tree, "prompt": store.FormatTaskTreePrompt(tree)},
		}, true, nil

	case "task.add_subtask":
		parentID := strArg(args, "id")
		sub, err := d.createTaskRecord(ctx, parentID, true, args)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Added subtask %s under %s", sub.ID, parentID), Done: sub}, true, nil

	case "task.indent":
		id := strArg(args, "id")
		all, byID, err := d.loadActiveTasks(ctx)
		if err != nil {
			return Result{}, true, err
		}
		cur, ok := byID[id]
		if !ok {
			return Result{}, true, store.ErrNotFound
		}
		curParent := normalizedParentID(cur, byID)
		var prevSib domain.Record
		if explicitParent := strings.TrimSpace(strArg(args, "parentId")); explicitParent != "" {
			if explicitParent == cur.ID || domain.TaskDescendantSet(all, cur.ID)[explicitParent] {
				return Result{}, true, errors.New("cannot indent a task under itself or one of its own subtasks")
			}
			target, exists := byID[explicitParent]
			if !exists {
				return Result{}, true, store.ErrNotFound
			}
			prevSib = target
		} else {
			// Fallback when invoked without UI visible context (CLI/MCP): pick immediately preceding sibling.
			sibs := orderedTaskChildren(all, byID, curParent, domain.TaskChecklistID(cur), d.store.TaskOrderRanks(ctx))
			curPos := -1
			for i, s := range sibs {
				if s.ID == cur.ID {
					curPos = i
					break
				}
			}
			if curPos <= 0 {
				return Result{ActionID: actionID, Message: "Cannot indent: no previous sibling"}, true, nil
			}
			prevSib = sibs[curPos-1]
		}
		newParentLevel := prevSib.IntProp("level")
		if newParentLevel < 1 {
			newParentLevel = 1
		}
		newLevel := newParentLevel + 1
		oldLevel := cur.IntProp("level")
		if oldLevel < 1 {
			oldLevel = 1
		}
		deltaLevel := newLevel - oldLevel

		// Append cur as the LAST child of prevSib so cur stays on the same visual row.
		listID := domain.TaskChecklistID(cur)
		prevKids := orderedTaskChildren(all, byID, prevSib.ID, listID, d.store.TaskOrderRanks(ctx))
		newSibs := make([]domain.Record, 0, len(prevKids)+1)
		for _, k := range prevKids {
			if k.ID != cur.ID {
				newSibs = append(newSibs, k)
			}
		}
		updated, err := d.store.Patch(ctx, cur.Ref(), map[string]any{
			"parentId": prevSib.ID,
			"level":    newLevel,
		})
		if err != nil {
			return Result{}, true, err
		}
		newSibs = append(newSibs, updated)
		if err := d.saveTaskSiblingOrder(ctx, listID, prevSib.ID, newSibs); err != nil {
			return Result{}, true, err
		}
		d.syncTaskChildOf(ctx, cur.Ref(), prevSib.ID)
		if deltaLevel != 0 {
			shiftDescendantLevels(ctx, d.store, cur.ID, deltaLevel)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Indented %s under %s", cur.Title(), prevSib.Title()), Done: updated}, true, nil

	case "task.outdent":
		id := strArg(args, "id")
		all, byID, err := d.loadActiveTasks(ctx)
		if err != nil {
			return Result{}, true, err
		}
		cur, ok := byID[id]
		if !ok {
			return Result{}, true, store.ErrNotFound
		}
		pid := normalizedParentID(cur, byID)
		parent, hasParent := byID[pid]
		if pid == "" || !hasParent {
			return Result{ActionID: actionID, Message: "Already a top-level task"}, true, nil
		}
		grandparentID := normalizedParentID(parent, byID)
		newLevel := parent.IntProp("level")
		if newLevel < 1 {
			newLevel = 1
		}
		oldLevel := cur.IntProp("level")
		if oldLevel < 1 {
			oldLevel = 2
		}
		deltaLevel := newLevel - oldLevel

		listID := domain.TaskChecklistID(cur)
		ranks := d.store.TaskOrderRanks(ctx)
		// Capture siblings that currently sit visually AFTER cur under parent.
		// When the UI supplies explicit visible following siblings, adopt ONLY those so
		// filtered/Today/scoped views never silently reparent hidden siblings.
		var afterSibs []domain.Record
		if rawAfter, hasExplicit := args["afterSiblingIds"]; hasExplicit {
			for _, sid := range parseStringListArg(rawAfter) {
				if sib, ok := byID[sid]; ok && sib.ID != cur.ID && normalizedParentID(sib, byID) == parent.ID {
					afterSibs = append(afterSibs, sib)
				}
			}
		} else {
			parentKids := orderedTaskChildren(all, byID, parent.ID, listID, ranks)
			seenCur := false
			for _, k := range parentKids {
				if k.ID == cur.ID {
					seenCur = true
					continue
				}
				if seenCur {
					afterSibs = append(afterSibs, k)
				}
			}
		}

		// Shift cur's existing descendants first (before adopting afterSibs, whose level does NOT change).
		if deltaLevel != 0 {
			shiftDescendantLevels(ctx, d.store, cur.ID, deltaLevel)
		}

		// Place cur IMMEDIATELY AFTER parent under grandparent in the list's itemOrder so cur stays in place.
		gpKids := orderedTaskChildren(all, byID, grandparentID, listID, ranks)
		updated, err := d.store.Patch(ctx, cur.Ref(), map[string]any{
			"parentId": grandparentID,
			"level":    newLevel,
		})
		if err != nil {
			return Result{}, true, err
		}
		newGPOrder := make([]domain.Record, 0, len(gpKids)+1)
		inserted := false
		for _, k := range gpKids {
			if k.ID == cur.ID {
				continue
			}
			newGPOrder = append(newGPOrder, k)
			if k.ID == parent.ID {
				newGPOrder = append(newGPOrder, updated)
				inserted = true
			}
		}
		if !inserted {
			newGPOrder = append(newGPOrder, updated)
		}
		if err := d.saveTaskSiblingOrder(ctx, listID, grandparentID, newGPOrder); err != nil {
			return Result{}, true, err
		}
		d.syncTaskChildOf(ctx, cur.Ref(), grandparentID)

		// Attach any following siblings as trailing children of cur (same row, same level!).
		if len(afterSibs) > 0 {
			curKids := orderedTaskChildren(all, byID, cur.ID, listID, ranks)
			adopted := slices.Clone(curKids)
			for _, sib := range afterSibs {
				patched, perr := d.store.Patch(ctx, sib.Ref(), map[string]any{
					"parentId": cur.ID,
					"level":    newLevel + 1,
				})
				if perr == nil {
					adopted = append(adopted, patched)
				} else {
					adopted = append(adopted, sib)
				}
				d.syncTaskChildOf(ctx, sib.Ref(), cur.ID)
			}
			_ = d.saveTaskSiblingOrder(ctx, listID, cur.ID, adopted)
		}
		// If outdenting in Today mode detached a task that was only on Today through its old
		// parent, stamp todayDate on it directly so it never vanishes from Today mode.
		if td := strArg(args, "todayDate"); td != "" {
			if !domain.TaskOnDate(updated, td) && !TodayTasks(ctx, d.store, td).Has(updated.ID) {
				hist := appendUniqueDate(updated.Props["todayHistory"], td)
				if stamped, perr := d.store.Patch(ctx, updated.Ref(), map[string]any{
					"todayDate":    td,
					"todayHistory": hist,
				}); perr == nil {
					updated = stamped
				}
			}
		}
		// Mirror Today retention for active workspace scopes.
		if scopeID := strArg(args, "scopeId"); scopeID != "" {
			updated = d.ensureTaskInScope(ctx, updated, scopeID)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Outdented %s to level %d", cur.Title(), newLevel), Done: updated}, true, nil

	case "task.mark_today":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		today := strArg(args, "date")
		if today == "" {
			today = time.Now().Local().Format("2006-01-02")
		}
		ensure := boolArg(args, "ensure", false)
		parent, inherits := TodayTasks(ctx, d.store, today).MarkedAbove(rec.ID)
		remaining, hadInHist := removeDate(rec.Props["todayHistory"], today)
		if rec.StringProp("todayDate") == today || hadInHist {
			if ensure {
				return Result{ActionID: actionID, Message: fmt.Sprintf("%s is already on Today (%s)", rec.Title(), today), Done: rec}, true, nil
			}
			nextDate := ""
			if len(remaining) > 0 {
				nextDate = remaining[len(remaining)-1]
			}
			updated, err := d.store.Patch(ctx, rec.Ref(), map[string]any{
				"todayDate":    nextDate,
				"todayHistory": remaining,
			})
			if err != nil {
				return Result{}, true, err
			}
			msg := fmt.Sprintf("Removed %s from Today (%s)", rec.Title(), today)
			if inherits {
				msg = fmt.Sprintf("Removed the mark of %s, but it stays on Today through its parent %s", rec.Title(), parent.Title())
			}
			return Result{ActionID: actionID, Message: msg, Done: updated}, true, nil
		}
		if inherits {
			return Result{ActionID: actionID, Message: fmt.Sprintf("%s is on Today through its parent %s; nothing changed", rec.Title(), parent.Title()), Done: rec}, true, nil
		}
		history := appendUniqueDate(rec.Props["todayHistory"], today)
		patch := map[string]any{
			"todayDate":    today,
			"todayHistory": history,
		}
		if boolArg(args, "temporary", false) {
			patch["temporary"] = true
		}
		updated, err := d.store.Patch(ctx, rec.Ref(), patch)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Marked %s for Today (%s)", rec.Title(), today), Done: updated}, true, nil

	case "task.rollover_today":
		id := strArg(args, "id")
		orig, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		// A subtask that is on a Today list only through a parent is not an item of its own.
		if parent, ok := anyDayTasks(ctx, d.store).MarkedAbove(orig.ID); ok && len(domain.TaskDates(orig)) == 0 {
			return Result{ActionID: actionID, Message: fmt.Sprintf("%s is on Today through its parent %s; roll that over instead", orig.Title(), parent.Title()), Done: orig}, true, nil
		}
		today := time.Now().Format("2006-01-02")
		cpProps := orig.Clone().Props
		cpProps["todayDate"] = today
		cpProps["todayHistory"] = appendUniqueDate(cpProps["todayHistory"], today)
		cpProps["rolledOverFrom"] = orig.ID
		cpProps["status"] = "todo"
		promoted, err := d.store.Create(ctx, "task", "", cpProps)
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.Relate(ctx, promoted.Ref(), "rolled_over_from", orig.Ref(), nil)
		d.applyInheritedProjects(ctx, promoted, nil, orig.Ref())
		return Result{ActionID: actionID, Message: fmt.Sprintf("Rolled over %s -> %s for %s (history preserved)", orig.ID, promoted.ID, today), Done: promoted}, true, nil

	case "task.hub_create_tag_view":
		rawTags := normalizeScopeTags(parseStringListArg(args["tags"]))
		if len(rawTags) == 0 {
			spec, _ := d.catalog.Get(actionID)
			return Result{ActionID: actionID, Message: spec.Title, UIEffect: actionID, Meta: args}, true, nil
		}
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			title = domain.DefaultTagViewTitle(rawTags)
		}
		createArgs := map[string]any{
			"title":       title,
			"tags":        rawTags,
			"tagMatch":    domain.NormalizeScopeTagMatch(strArg(args, "tagMatch")),
			"icon":        cmp.Or(strings.TrimSpace(strArg(args, "icon")), "#"),
			"color":       cmp.Or(strings.TrimSpace(strArg(args, "color")), "pink"),
			"defaultPage": "tasks",
			"pinned":      boolArg(args, "pinned", false),
			"activate":    boolArg(args, "activate", false),
		}
		res, err := d.dispatchScopeCreate(ctx, actionID, createArgs)
		if err != nil {
			return Result{}, true, err
		}
		res.UIEffect = actionID
		return res, true, nil

	case "task.send_prompt":
		res, err := d.sendTaskPrompt(ctx, args)
		return res, true, err

	case "task.assign":
		res, err := d.dispatchTaskAssign(ctx, actionID, args)
		return res, true, err

	case "task.dispatch_agent":
		res, err := d.dispatchTaskAgent(ctx, actionID, args)
		return res, true, err

	case "task.run_pipeline":
		id := strArg(args, "id")
		pipeID := strArg(args, "pipelineId")
		if pipeID == "" {
			pipes, err := d.store.List(ctx, domain.Query{Kind: "pipeline", Filters: map[string]string{"taskId": id}})
			if err != nil {
				return Result{}, true, err
			}
			if len(pipes) == 0 {
				allPipes, _ := d.store.List(ctx, domain.Query{Kind: "pipeline"})
				if len(allPipes) == 0 {
					return Result{}, true, errors.New("no reusable pipelines defined yet — create one on the Pipelines page")
				}
				pipes = allPipes[:1]
			}
			pipeID = pipes[0].ID
		}
		if id != "" {
			_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "task", ID: id}, "dispatchedAt", time.Now().UTC().Format(time.RFC3339))
		}
		runArgs := map[string]any{"id": pipeID, "taskId": id}
		if _, hasWait := args["wait"]; hasWait {
			runArgs["wait"] = boolArg(args, "wait", true)
		}
		res, err := d.Execute(ctx, "pipeline.run", runArgs)
		return res, true, err
	}
	return Result{}, false, nil
}

func orderedTaskChildren(all []domain.Record, _ map[string]domain.Record, parentID, listID string, ranks map[string]int) []domain.Record {
	var scoped []domain.Record
	for _, t := range all {
		if listID != "" && domain.TaskChecklistID(t) != listID {
			continue
		}
		scoped = append(scoped, t)
	}
	return domain.BuildTaskTree(scoped, ranks).Siblings(parentID)
}

func shiftDescendantLevels(ctx context.Context, st *store.Store, rootID string, delta int) {
	tree, err := st.TaskTree(ctx, rootID)
	if err != nil || len(tree) <= 1 {
		return
	}
	for _, desc := range tree[1:] {
		lvl := desc.IntProp("level")
		if lvl < 1 {
			lvl = 2
		}
		next := lvl + delta
		if next < 1 {
			next = 1
		}
		_, _ = st.SetProperty(ctx, desc.Ref(), "level", next)
	}
}

func (d *Dispatcher) createTaskRecord(ctx context.Context, parentID string, requireParent bool, args map[string]any) (domain.Record, error) {
	if requireParent {
		if _, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: parentID}); err != nil {
			return domain.Record{}, err
		}
	}
	props := newTaskProps(d.saved(ctx), parentID, requireParent, args)
	if body, ok := props["body"].(string); ok {
		props["body"] = d.rewriteMarkdownLinks(ctx, body)
	}
	rec, err := d.store.Create(ctx, "task", strArg(args, newIDArg), props)
	if err != nil {
		return domain.Record{}, err
	}
	var taskParents []domain.Ref
	if parentID != "" {
		pRef := domain.Ref{Kind: "task", ID: parentID}
		_, _ = d.store.Relate(ctx, rec.Ref(), "child_of", pRef, nil)
		taskParents = append(taskParents, pRef)
	}
	d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), taskParents...)
	if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
		rec = fresh
	}
	return rec, nil
}

// newTaskProps is what a new task has. It asks find only, so that a window comes to the same.
func newTaskProps(find finder, parentID string, requireParent bool, args map[string]any) map[string]any {
	level := 1
	var parent domain.Record
	if parentID != "" || requireParent {
		level = 2
		if p, ok := find(domain.Ref{Kind: "task", ID: parentID}); ok {
			parent = p
			level = p.IntProp("level") + 1
		}
		if requireParent && level < 2 {
			level = 2
		}
	}
	harness := strArg(args, "harness")
	cwd := strArg(args, "cwd")
	priority := cmp.Or(strArg(args, "priority"), "p2")
	if requireParent {
		priority = cmp.Or(strArg(args, "priority"), parent.StringProp("priority"), "p2")
		harness = parent.StringProp("harness")
		cwd = parent.StringProp("cwd")
	} else if harness == "" {
		harness = store.DefaultHarnessOf(find)
	}
	status := strArg(args, "status")
	checklistID := cmp.Or(strArg(args, "checklistId"), parent.StringProp("checklistId"))
	if status == "" {
		status = "todo"
		if checklistID != "" {
			if cl, ok := find(domain.Ref{Kind: "checklist", ID: checklistID}); ok {
				if states := domain.ChecklistStates(cl, true); len(states) > 0 {
					status = states[0].Name
				}
			}
		}
	}
	props := map[string]any{
		"title": strArg(args, "title"), "status": status, "priority": priority,
		"level": level, "parentId": parentID, "harness": harness, "cwd": cwd,
	}
	if checklistID != "" {
		props["checklistId"] = checklistID
	}
	if body := strArg(args, "body"); body != "" {
		props["body"] = body
	}
	if td := strArg(args, "todayDate"); td != "" {
		props["todayDate"] = td
		props["todayHistory"] = []string{td}
	}
	return props
}

func (d *Dispatcher) taskListStates(ctx context.Context, task domain.Record) []domain.ListState {
	if d.store == nil {
		return domain.DefaultTaskStates()
	}
	return listStates(d.saved(ctx), task)
}

func listStates(find finder, task domain.Record) []domain.ListState {
	cl, ok := find(domain.Ref{Kind: "checklist", ID: domain.TaskChecklistID(task)})
	if !ok {
		return domain.DefaultTaskStates()
	}
	return domain.ChecklistStates(cl, true)
}

func (d *Dispatcher) checklistItemStates(ctx context.Context, item domain.Record) []domain.ListState {
	if d.store != nil {
		if cid := strings.TrimSpace(item.StringProp("checklistId")); cid != "" {
			if cl, ok := d.saved(ctx)(domain.Ref{Kind: "checklist", ID: cid}); ok && cl.Props != nil && cl.Props["states"] != nil {
				return domain.ParseListStates(cl.Props["states"])
			}
		}
	}
	return domain.ParseListStates([]string{"open", "done"})
}

func stepListState(states []domain.ListState, current string, delta int) domain.ListState {
	if len(states) == 0 {
		return domain.ListState{Name: "open"}
	}
	want := strings.ToLower(strings.TrimSpace(current))
	idx := 0
	for i, st := range states {
		if strings.ToLower(strings.TrimSpace(st.Name)) == want {
			idx = i
			break
		}
	}
	next := ((idx+delta)%len(states) + len(states)) % len(states)
	return states[next]
}

func terminalStateName(states []domain.ListState) string {
	for _, st := range states {
		if st.Terminal {
			return st.Name
		}
	}
	return "done"
}

// endState is the state in which a subtask ends when the task above it ends in this one.
func endState(states []domain.ListState, above string) string {
	if domain.IsTerminalState(states, above) {
		return above
	}
	return terminalStateName(states)
}

func (d *Dispatcher) taskCascadeDoneEnabled(ctx context.Context) bool {
	return d.store.SettingBool(ctx, "task.cascade_done", true)
}

func (d *Dispatcher) cascadeTaskDone(ctx context.Context, parentID string) int {
	return d.cascadeTaskTerminal(ctx, parentID, "done")
}

func (d *Dispatcher) cascadeTaskTerminal(ctx context.Context, parentID, doneStatus string) int {
	tree, err := d.store.TaskTree(ctx, parentID)
	if err != nil || len(tree) <= 1 {
		return 0
	}
	n := 0
	for _, sub := range tree[1:] {
		subStates := d.taskListStates(ctx, sub)
		if domain.IsTerminalState(subStates, sub.StringProp("status")) {
			continue
		}
		target := endState(subStates, doneStatus)
		if _, err := d.store.SetProperty(ctx, sub.Ref(), "status", target); err == nil {
			n++
		}
	}
	return n
}

func removeDate(raw any, target string) ([]string, bool) {
	items := normalizeUniqueStrings(parseStringListArg(raw), nil, false)
	var out []string
	removed := false
	for _, s := range items {
		if s == target {
			removed = true
		} else {
			out = append(out, s)
		}
	}
	return out, removed
}

func appendUniqueDate(raw any, date string) []string {
	out := parseStringListArg(raw)
	if !slices.Contains(out, date) {
		out = append(out, date)
	}
	return out
}

// TaskPromptTarget picks a live pane for a rooted task tree, preferring direct
// attachments and then the most recently active pane in the subtree.
func TaskPromptTarget(tree []domain.Record, panes []mux.PaneInfo) string {
	ids := make(map[string]bool, len(tree))
	for _, t := range tree {
		ids[t.ID] = true
	}
	var best mux.PaneInfo
	for _, p := range panes {
		if !p.Alive || !ids[p.TaskID] {
			continue
		}
		direct, own := p.TaskID == tree[0].ID, best.TaskID == tree[0].ID
		newer := cmp.Or(p.LastOutput, p.StartedAt).After(cmp.Or(best.LastOutput, best.StartedAt))
		if best.ID == "" || direct && !own || direct == own && newer {
			best = p
		}
	}
	return best.ID
}

func (d *Dispatcher) enrichPanesForTasks(ctx context.Context, tree []domain.Record, panes []mux.PaneInfo) []mux.PaneInfo {
	if len(panes) == 0 || len(tree) == 0 || d.store == nil {
		return panes
	}
	treeIDs := make(map[string]bool, len(tree))
	for _, t := range tree {
		treeIDs[t.ID] = true
	}
	relTask := map[string]string{}
	for _, t := range tree {
		rels, _ := d.store.Related(ctx, t.Ref(), "")
		for _, rel := range rels {
			switch rel.Edge {
			case "relates_to", "works_on", "tracks", "claims", "taskId", "has_artifact", "references", "asks":
			default:
				continue
			}
			var paneID string
			switch {
			case rel.From.Kind == "pane" && rel.To == t.Ref():
				paneID = rel.From.ID
			case rel.To.Kind == "pane" && rel.From == t.Ref():
				paneID = rel.To.ID
			default:
				continue
			}
			if relTask[paneID] == "" || t.ID == tree[0].ID {
				relTask[paneID] = t.ID
			}
		}
	}
	out := make([]mux.PaneInfo, len(panes))
	for i, p := range panes {
		if !treeIDs[p.TaskID] {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: p.ID}); err == nil {
				if tid := rec.StringProp("taskId"); treeIDs[tid] {
					p.TaskID = tid
				}
			}
		}
		if !treeIDs[p.TaskID] {
			if tid := relTask[p.ID]; tid != "" {
				p.TaskID = tid
			}
		}
		out[i] = p
	}
	return out
}

func (d *Dispatcher) sendTaskPrompt(ctx context.Context, args map[string]any) (Result, error) {
	id, text := strArg(args, "id"), d.stripPrompt(ctx, strArg(args, "text"))
	tree, err := d.store.TaskTree(ctx, id)
	if err != nil {
		return Result{}, fmt.Errorf("task %q: %w", id, err)
	}
	if strings.TrimSpace(text) == "" {
		return Result{}, errors.New("prompt text is required")
	}
	task := tree[0]
	paneID := strArg(args, "paneId")
	if boolArg(args, "spawnNew", false) {
		paneID = ""
	} else if paneID == "" && d.mux != nil {
		paneID = TaskPromptTarget(tree, d.enrichPanesForTasks(ctx, tree, d.mux.List()))
	}
	data := map[string]any{"taskId": id, "spawned": paneID == ""}
	var message string
	if paneID == "" {
		harness, profileID := d.taskProgram(ctx, task, args, text)
		spawnArgs := map[string]any{
			"harness": harness, "title": fmt.Sprintf("%s · %s", task.Title(), harness),
			"cwd": task.StringProp("cwd"), "taskId": id, "prompt": text, "profileId": profileID,
		}
		passLaunchChoice(spawnArgs, args)
		if h := strArg(spawnArgs, "harness"); h != "" {
			spawnArgs["title"] = fmt.Sprintf("%s · %s", task.Title(), h)
			harness = h
		}
		res, err := d.Execute(ctx, "pane.spawn", spawnArgs)
		if err != nil {
			return Result{}, err
		}
		paneID = res.Data.(domain.Record).ID
		message = fmt.Sprintf("Spawned %s pane and sent prompt for %s", harness, task.Title())
	} else {
		pane, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
		title, harness := pane.Title(), pane.StringProp("harness")
		if d.mux != nil {
			info, ok := d.mux.Get(paneID)
			if !ok || !info.Alive {
				return Result{}, fmt.Errorf("pane %q is not running", paneID)
			}
			title, harness = cmp.Or(info.Title, title), cmp.Or(info.Harness, harness)
			sending, err := d.SendToPane(ctx, PaneText{PaneID: paneID, Text: text, TaskID: id, Feed: true})
			if err != nil {
				return Result{}, err
			}
			if !sending.Sent {
				res := sending.result("task.send_prompt")
				data["paneId"], data["messageId"] = paneID, sending.Message.ID
				res.Done = data
				return res, nil
			}
		} else if err != nil {
			return Result{}, fmt.Errorf("pane %q not found: %w", paneID, err)
		}
		turn, err := turns.For(d.store).Begin(ctx, turns.BeginInput{
			Role: "user", Status: "working", Prompt: text, Unread: false,
			Harness: cmp.Or(harness, task.StringProp("harness"), d.store.DefaultHarness(ctx)),
			PaneID:  paneID, TaskID: id,
			InitiatedBy: d.turnInitiatedBy(ctx, pane),
		})
		if err != nil {
			return Result{}, err
		}
		if _, err := d.store.Relate(ctx, turn.Ref(), "about", task.Ref(), nil); err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, turn, nil, task.Ref(), domain.Ref{Kind: "pane", ID: paneID})
		d.scanUserPrompt(ctx, paneID, id, text)
		workers.AutoTagAndSummarizeOutgoing(ctx, d.store, turn.ID, id, paneID)
		data["turnId"] = turn.ID
		message = fmt.Sprintf("Sent prompt to %s for %s", title, task.Title())
	}
	if task.StringProp("status") == "todo" {
		if _, err := d.store.SetProperty(ctx, task.Ref(), "status", "in_progress"); err != nil {
			return Result{}, err
		}
	}
	data["paneId"] = paneID
	return Result{ActionID: "task.send_prompt", Message: message, Done: data}, nil
}
