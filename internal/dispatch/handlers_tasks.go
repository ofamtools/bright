package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
	"bright/internal/turns"
)

func (d *Dispatcher) dispatchTaskAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	if res, handled, err := d.dispatchTaskMoveAction(ctx, actionID, args); handled {
		return res, true, err
	}
	switch actionID {
	case "task.list":
		filters := map[string]string{}
		if st := strArg(args, "status"); st != "" {
			filters["status"] = st
		}
		recs, err := d.store.List(ctx, domain.Query{
			Kind:            "task",
			Tag:             strArg(args, "tag"),
			Filters:         filters,
			IncludeArchived: boolArg(args, "includeArchived", false),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d task(s)", len(recs)), Data: recs}, true, nil

	case "task.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		level := 1
		parentID := strArg(args, "parentId")
		if parentID != "" {
			if parent, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: parentID}); err == nil {
				level = parent.IntProp("level") + 1
			} else {
				level = 2
			}
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		props := map[string]any{
			"title":    title,
			"status":   "todo",
			"priority": cmp.Or(strArg(args, "priority"), "p2"),
			"level":    level,
			"parentId": parentID,
			"harness":  harness,
			"cwd":      strArg(args, "cwd"),
		}
		if body := strArg(args, "body"); body != "" {
			props["body"] = body
		}
		if td := strArg(args, "todayDate"); td != "" {
			props["todayDate"] = td
			props["todayHistory"] = []string{td}
		}
		rec, err := d.store.Create(ctx, "task", "", props)
		if err != nil {
			return Result{}, true, err
		}
		var taskParents []domain.Ref
		if parentID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "child_of", domain.Ref{Kind: "task", ID: parentID}, nil)
			taskParents = append(taskParents, domain.Ref{Kind: "task", ID: parentID})
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), taskParents...)
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created task %s", rec.ID), Done: rec}, true, nil

	case "task.cycle_status":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		order := []string{"todo", "in_progress", "review", "done"}
		cur := rec.StringProp("status")
		next := order[0]
		for i, st := range order {
			if st == cur {
				next = order[(i+1)%len(order)]
				break
			}
		}
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", next)
		if err != nil {
			return Result{}, true, err
		}
		if next == "done" && d.taskCascadeDoneEnabled(ctx) {
			if n := d.cascadeTaskDone(ctx, id); n > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> done (+%d subtask(s))", id, n), Done: updated}, true, nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> %s", id, next), Done: updated}, true, nil

	case "task.pick_status":
		id := strArg(args, "id")
		status := strArg(args, "status")
		if id == "" || status == "" {
			return Result{ActionID: actionID, Message: "Open status picker", UIEffect: actionID, Meta: args}, true, nil
		}
		if status == "done" && d.taskCascadeDoneEnabled(ctx) {
			res, err := d.Execute(ctx, "task.complete", map[string]any{"id": id, "cascadeSubtasks": true})
			return res, true, err
		}
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "task", ID: id}, "status", status)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", rec.Title(), status), Done: rec}, true, nil

	case "task.pick_priority":
		id := strArg(args, "id")
		prio := strArg(args, "priority")
		if id == "" || prio == "" {
			return Result{ActionID: actionID, Message: "Open priority picker", UIEffect: actionID, Meta: args}, true, nil
		}
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "task", ID: id}, "priority", prio)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", rec.Title(), prio), Done: rec}, true, nil

	case "task.complete":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", "done")
		if err != nil {
			return Result{}, true, err
		}
		cascaded := 0
		if boolArg(args, "cascadeSubtasks", true) {
			cascaded = d.cascadeTaskDone(ctx, id)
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
		parent, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: parentID})
		if err != nil {
			return Result{}, true, err
		}
		title := strArg(args, "title")
		level := parent.IntProp("level") + 1
		if level < 2 {
			level = 2
		}
		subProps := map[string]any{
			"title":    title,
			"status":   "todo",
			"priority": cmp.Or(strArg(args, "priority"), parent.StringProp("priority"), "p2"),
			"level":    level,
			"parentId": parentID,
			"harness":  parent.StringProp("harness"),
			"cwd":      parent.StringProp("cwd"),
		}
		if body := strArg(args, "body"); body != "" {
			subProps["body"] = body
		}
		if td := strArg(args, "todayDate"); td != "" {
			subProps["todayDate"] = td
			subProps["todayHistory"] = []string{td}
		}
		sub, err := d.store.Create(ctx, "task", "", subProps)
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.Relate(ctx, sub.Ref(), "child_of", parent.Ref(), nil)
		d.applyInheritedProjects(ctx, sub, parseStringListArg(args["projectId"]), parent.Ref())
		if fresh, ferr := d.store.Get(ctx, sub.Ref()); ferr == nil {
			sub = fresh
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
			sibs := orderedTaskChildren(all, byID, curParent)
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

		// Normalize prevSib's existing children orders (fixing order==0 sorting after order>0)
		// and append cur as the LAST child of prevSib so cur stays on the same visual row.
		prevKids := orderedTaskChildren(all, byID, prevSib.ID)
		existing := make([]domain.Record, 0, len(prevKids))
		for _, k := range prevKids {
			if k.ID != cur.ID {
				existing = append(existing, k)
			}
		}
		if err := d.reindexTaskSiblings(ctx, existing); err != nil {
			return Result{}, true, err
		}
		newOrder := (len(existing) + 1) * 10
		updated, err := d.store.Patch(ctx, cur.Ref(), map[string]any{
			"parentId": prevSib.ID,
			"level":    newLevel,
			"order":    newOrder,
		})
		if err != nil {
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
			parentKids := orderedTaskChildren(all, byID, parent.ID)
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

		// Reindex grandparent's children with cur inserted IMMEDIATELY AFTER parent so cur stays in place!
		gpKids := orderedTaskChildren(all, byID, grandparentID)
		newGPOrder := make([]domain.Record, 0, len(gpKids)+1)
		inserted := false
		for _, k := range gpKids {
			if k.ID == cur.ID {
				continue
			}
			newGPOrder = append(newGPOrder, k)
			if k.ID == parent.ID {
				newGPOrder = append(newGPOrder, cur)
				inserted = true
			}
		}
		if !inserted {
			newGPOrder = append(newGPOrder, cur)
		}

		var updated domain.Record
		for i, k := range newGPOrder {
			ord := (i + 1) * 10
			if k.ID == cur.ID {
				updated, err = d.store.Patch(ctx, cur.Ref(), map[string]any{
					"parentId": grandparentID,
					"level":    newLevel,
					"order":    ord,
				})
				if err != nil {
					return Result{}, true, err
				}
			} else if k.IntProp("order") != ord {
				_, _ = d.store.SetProperty(ctx, k.Ref(), "order", ord)
			}
		}
		d.syncTaskChildOf(ctx, cur.Ref(), grandparentID)

		// Attach any following siblings as trailing children of cur (same row, same level!).
		if len(afterSibs) > 0 {
			curKids := orderedTaskChildren(all, byID, cur.ID)
			_ = d.reindexTaskSiblings(ctx, curKids)
			nextOrd := (len(curKids) + 1) * 10
			for _, sib := range afterSibs {
				_, _ = d.store.Patch(ctx, sib.Ref(), map[string]any{
					"parentId": cur.ID,
					"level":    newLevel + 1,
					"order":    nextOrd,
				})
				d.syncTaskChildOf(ctx, sib.Ref(), cur.ID)
				nextOrd += 10
			}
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

	case "task.fold", "task.open_list", "task.leave_list", "checklist_item.fold", "task.hub_compose", "task.hub_pick_target", "task.hub_cycle_view", "task.hub_cycle_today_view", "task.hub_cycle_tab", "task.hub_toggle_split", "task.hub_toggle_dock",
		"task.hub_cycle_lane_scope", "task.hub_cycle_tag", "task.hub_custom_view", "task.hub_filter_threads", "task.hub_filter_artifacts", "task.hub_page":
		spec, _ := d.catalog.Get(actionID)
		return Result{ActionID: actionID, Message: spec.Title, UIEffect: actionID, Meta: args}, true, nil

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
		id := strArg(args, "id")
		tree, err := d.store.TaskTree(ctx, id)
		if err != nil {
			return Result{}, true, err
		}
		taskRec := tree[0]
		harness, profileID := d.taskProgram(ctx, taskRec, args, strArg(args, "prompt"))
		prompt := strArg(args, "prompt")
		treeBlock := store.FormatTaskTreePrompt(tree)
		if prompt == "" {
			prompt = "Work through the current task and all of its subtasks and mark each subtask done via bright/MCP as you finish it. If this repo has a Bright release queue, do not run test suites or release yourself — commit when code is done and hand off via `bright queue add --handoff <file>` so Bright handles final code review, combined testing, and releasing:\n\n" + treeBlock
		} else {
			prompt = prompt + "\n\n" + treeBlock
		}
		cwd := strArg(args, "cwd")
		if cwd == "" {
			cwd = taskRec.StringProp("cwd")
		}
		var projIDs []string
		if !boolArg(args, withoutProject, false) {
			projIDs = d.resolveInheritedProjects(ctx, parseStringListArg(args["projectId"]), taskRec.Ref())
		}
		spawnArgs := map[string]any{
			"harness": harness,
			"title":   fmt.Sprintf("%s · %s", taskRec.Title(), harness),
			"cwd":     cwd,
			"taskId":  taskRec.ID, "profileId": profileID,
		}
		passLaunchChoice(spawnArgs, args)
		if len(projIDs) > 0 {
			spawnArgs["projectId"] = projIDs[0]
			if projRec, perr := d.store.Get(ctx, domain.Ref{Kind: "project", ID: projIDs[0]}); perr == nil {
				prompt = fmt.Sprintf("Project: %s (`%s`) — run `bright project context --id %s` (or MCP `project.context`) to fetch important saved project context.\n\n%s",
					projRec.Title(), projRec.ID, projRec.ID, prompt)
			}
		}
		spawnArgs["prompt"] = prompt
		spawnRes, err := d.Execute(ctx, "pane.spawn", spawnArgs)
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.SetProperty(ctx, taskRec.Ref(), "status", "in_progress")
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Dispatched %s for %s (+%d subtasks)", harness, taskRec.ID, len(tree)-1),
			Done:     spawnRes.Data,
			UIEffect: "focus_agents",
		}, true, nil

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
		res, err := d.Execute(ctx, "pipeline.run", map[string]any{"id": pipeID, "taskId": id})
		return res, true, err
	}
	return Result{}, false, nil
}

func orderedTaskChildren(all []domain.Record, byID map[string]domain.Record, parentID string) []domain.Record {
	var kids []domain.Record
	for _, t := range all {
		pid := t.StringProp("parentId")
		if pid != "" {
			if _, ok := byID[pid]; !ok {
				pid = ""
			}
		}
		if pid == parentID {
			kids = append(kids, t)
		}
	}
	sort.SliceStable(kids, func(i, j int) bool {
		oi, oj := kids[i].IntProp("order"), kids[j].IntProp("order")
		if oi != oj {
			if oi == 0 {
				return false
			}
			if oj == 0 {
				return true
			}
			return oi < oj
		}
		return kids[i].CreatedAt.Before(kids[j].CreatedAt)
	})
	return kids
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

func (d *Dispatcher) taskCascadeDoneEnabled(ctx context.Context) bool {
	s, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "task.cascade_done"})
	if err != nil {
		return true
	}
	v := strings.ToLower(strings.TrimSpace(s.StringProp("value")))
	return v != "false" && v != "0" && v != "no" && v != "off"
}

func (d *Dispatcher) cascadeTaskDone(ctx context.Context, parentID string) int {
	tree, err := d.store.TaskTree(ctx, parentID)
	if err != nil || len(tree) <= 1 {
		return 0
	}
	n := 0
	for _, sub := range tree[1:] {
		if sub.StringProp("status") == "done" {
			continue
		}
		if _, err := d.store.SetProperty(ctx, sub.Ref(), "status", "done"); err == nil {
			n++
		}
	}
	return n
}

func removeDate(raw any, target string) ([]string, bool) {
	var out []string
	removed := false
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if s == target {
			removed = true
			return
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	switch t := raw.(type) {
	case []string:
		for _, s := range t {
			add(s)
		}
	case []any:
		for _, v := range t {
			add(domain.FormatValue(v))
		}
	}
	return out, removed
}

func appendUniqueDate(raw any, date string) []string {
	var out []string
	switch t := raw.(type) {
	case []string:
		out = append(out, t...)
	case []any:
		for _, v := range t {
			out = append(out, domain.FormatValue(v))
		}
	}
	for _, d := range out {
		if d == date {
			return out
		}
	}
	return append(out, date)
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
	id, text := strArg(args, "id"), strArg(args, "text")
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
		res, err := d.Execute(ctx, "pane.spawn", map[string]any{
			"harness": harness, "title": fmt.Sprintf("%s · %s", task.Title(), harness),
			"cwd": task.StringProp("cwd"), "taskId": id, "prompt": text, "profileId": profileID,
		})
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
		})
		if err != nil {
			return Result{}, err
		}
		if _, err := d.store.Relate(ctx, turn.Ref(), "about", task.Ref(), nil); err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, turn, nil, task.Ref(), domain.Ref{Kind: "pane", ID: paneID})
		d.scanUserPrompt(ctx, paneID, id, text)
		AutoTagAndSummarizeOutgoing(ctx, d.store, turn.ID, id, paneID)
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
