package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"bright/internal/buildinfo"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/store"
)

func (d *Dispatcher) dispatchBuiltin(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if res, handled, err := d.dispatchScopeAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchMarkAndBulkAction(ctx, actionID, args); handled {
		return res, err
	}
	if res, handled, err := d.dispatchQuestionBatchAction(ctx, actionID, args); handled {
		return res, err
	}
	switch actionID {
	case "dot.list", "dot.next", "dot.prev", "dot.open", "dot.clear", "dot.cycle_style":
		return d.dispatchDotAction(ctx, actionID, args)

	case "usage.refresh", "usage.summary", "integration.check":
		return d.dispatchProviderUsageAction(ctx, actionID, args)

	case "extension.discover", "extension.run", "cli_action.run":
		return d.dispatchExtensionAction(ctx, actionID, args)

	case "lane.create", "lane.sublane", "lane.claim", "lane.status", "lane.attach":
		return d.DispatchLaneVerb(ctx, actionID, args)

	// --- Universal Record & Schema ---
	case "record.list":
		recs, err := d.store.List(ctx, domain.Query{
			Kind:            strArg(args, "kind"),
			Search:          strArg(args, "search"),
			Tag:             strArg(args, "tag"),
			Limit:           intArg(args, "limit"),
			IncludeArchived: boolArg(args, "includeArchived", false),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d record(s)", len(recs)), Data: recs}, nil

	case "record.show":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		rels, _ := d.store.Related(ctx, ref, "")
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s · %s", rec.Ref(), rec.Title()),
			Data:     map[string]any{"record": rec, "relations": rels},
		}, nil

	case "record.create":
		kind := strArg(args, "kind")
		if kind == "" {
			return Result{}, errors.New("kind is required")
		}
		props := maps.Clone(jsonMapArg(args, "props"))
		if props == nil {
			props = map[string]any{}
		}
		if err := d.resolveProperties(ctx, kind, props, false); err != nil {
			return Result{}, err
		}
		if title := strArg(args, "title"); title != "" {
			props["title"] = title
		}
		rec, err := d.store.Create(ctx, kind, strArg(args, "id"), props)
		if err != nil {
			return Result{}, err
		}
		var parentRefs []domain.Ref
		if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: tid})
		}
		if pid := strings.TrimSpace(rec.StringProp("parentId")); pid != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: kind, ID: pid})
		}
		if paneID := strings.TrimSpace(rec.StringProp("paneId")); paneID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: paneID})
		}
		if orchID := strings.TrimSpace(rec.StringProp("orchestratorPaneId")); orchID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: orchID})
		}
		if laneID := strings.TrimSpace(rec.StringProp("laneId")); laneID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "lane", ID: laneID})
		}
		if rid := strings.TrimSpace(rec.StringProp("runId")); rid != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "run", ID: rid})
		}
		if wid := strings.TrimSpace(rec.StringProp("worktreeId")); wid != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "worktree", ID: wid})
		}
		if repoID := strings.TrimSpace(rec.StringProp("repoId")); repoID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "repo", ID: repoID})
		}
		explicitProjs := parseStringListArg(args["projects"])
		if pid := strings.TrimSpace(strArg(args, "projectId")); pid != "" {
			explicitProjs = append(explicitProjs, pid)
		}
		d.applyInheritedProjects(ctx, rec, explicitProjs, parentRefs...)
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		var warnings []string
		switch rec.Kind {
		case "lane":
			rec = d.syncLanePaneGraph(ctx, rec)
			warnings = d.laneSoftWarnings(ctx, rec, true, "")
		case "pane":
			rec = d.syncPaneLaneGraph(ctx, rec, rec.StringProp("laneId"), "")
			warnings = d.paneSoftWarnings(ctx, rec, false)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created %s", rec.Ref()), Data: rec, Warnings: warnings}, nil

	case "record.set":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		key := strArg(args, "key")
		if ref.IsZero() || key == "" {
			return Result{}, errors.New("kind, id, and key are required")
		}
		value := args["value"]
		if value == nil {
			value = ""
		}
		props := map[string]any{key: value}
		if err := d.resolveProperties(ctx, ref.Kind, props, true); err != nil {
			return Result{}, err
		}
		rec, err := d.setPropertyWithRules(ctx, ref, key, props[key])
		if err != nil {
			return Result{}, err
		}
		var warnings []string
		switch ref.Kind {
		case "lane":
			if key == "paneId" || key == "orchestratorPaneId" || key == "parentId" {
				rec = d.syncLanePaneGraph(ctx, rec)
			}
			warnings = d.laneSoftWarnings(ctx, rec, false, key)
		case "pane":
			if key == "laneId" || key == "parentId" {
				rec = d.syncPaneLaneGraph(ctx, rec, rec.StringProp("laneId"), "")
			}
		}
		if ref.Kind == "task" && key == "status" && strings.EqualFold(domain.FormatValue(props[key]), "done") && d.taskCascadeDoneEnabled(ctx) {
			if n := d.cascadeTaskDone(ctx, ref.ID); n > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Set %s.status=done (+%d subtask(s))", rec.Ref(), n), Data: rec}, nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Set %s.%s", rec.Ref(), key), Data: rec, Warnings: warnings}, nil

	case "record.toggle_star", "record.toggle_pin":
		prop := "starred"
		if actionID == "record.toggle_pin" {
			prop = "pinned"
		}
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		if ref.IsZero() {
			return Result{}, errors.New("kind and id are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp(prop)
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), prop, next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s=%v", rec.Ref(), prop, next), Data: updated}, nil

	case "record.delete":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		permanent := boolArg(args, "permanent", false)
		closedLive := false
		if ref.Kind == "pane" && d.mux != nil {
			if err := d.mux.Close(ref.ID); err == nil {
				closedLive = true
			}
		}
		if permanent {
			if err := d.store.Delete(ctx, ref); err != nil {
				if !(closedLive && errors.Is(err, store.ErrNotFound)) {
					return Result{}, err
				}
			}
			if closedLive {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & permanently deleted %s", ref), Data: ref}, nil
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Permanently deleted %s (u to undo)", ref), Data: ref}, nil
		}
		if ref.Kind == "pane" {
			rec, err := d.store.Patch(ctx, ref, map[string]any{
				"archived":   true,
				"archivedAt": time.Now().UTC().Format(time.RFC3339),
				"runStatus":  "archived",
			})
			if err != nil {
				if closedLive && errors.Is(err, store.ErrNotFound) {
					return Result{ActionID: actionID, Message: fmt.Sprintf("Archived & closed %s", ref), Data: ref}, nil
				}
				return Result{}, err
			}
			if closedLive {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Archived & closed %s (u to undo)", ref), Data: rec}, nil
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Archived %s (u to undo)", ref), Data: rec}, nil
		}
		rec, err := d.store.Archive(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Archived %s (u to undo)", ref), Data: rec}, nil

	case "record.restore":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Unarchive(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Restored %s", ref), Data: rec}, nil

	case "record.duplicate":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		orig, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		cpProps := orig.Clone().Props
		if title := orig.StringProp("title"); title != "" {
			cpProps["title"] = title + " (copy)"
		}
		dup, err := d.store.Create(ctx, orig.Kind, "", cpProps)
		if err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, dup, nil, orig.Ref())
		return Result{ActionID: actionID, Message: fmt.Sprintf("Duplicated -> %s", dup.Ref()), Data: dup}, nil

	case "record.rename":
		oldKind := strArg(args, "kind")
		oldID := strArg(args, "id")
		newID := strArg(args, "newId")
		newKind := strArg(args, "newKind")
		if newKind == "" {
			newKind = oldKind
		}
		if oldKind == "" || oldID == "" || newID == "" {
			return Result{}, errors.New("kind, id, and newId are required")
		}
		res, err := d.store.Relink(ctx, domain.Ref{Kind: oldKind, ID: oldID}, domain.Ref{Kind: newKind, ID: newID})
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Renamed %s -> %s (%d relation(s), %d record(s) updated)", res.OldRef, res.NewRef, res.RelationsUpdated, res.RecordsUpdated),
			Data:     res,
		}, nil

	case "shell.run":
		return d.DispatchShellRun(ctx, args)

	case "record.copy":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		copied := RecordCopyText(rec)
		copyClipboardAsync(copied)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Copied %s: %s", rec.Kind, rec.Title()), Data: rec}, nil

	case "record.paste":
		kind := strings.TrimSpace(strArg(args, "kind"))
		id := strings.TrimSpace(strArg(args, "id"))
		afterID := strings.TrimSpace(strArg(args, "afterId"))
		text := strings.TrimSpace(strArg(args, "text"))

		var cpProps map[string]any
		if kind != "" && id != "" {
			orig, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
			if err != nil {
				return Result{}, err
			}
			cpProps = orig.Clone().Props
		} else if text != "" {
			if kind == "" {
				kind = "task"
			}
			cpProps = map[string]any{"title": text}
			if kind == "task" {
				cpProps["body"] = text
				cpProps["status"] = "todo"
			}
		} else {
			return Result{}, errors.New("nothing to paste (provide kind+id or text)")
		}

		if kind == "task" && afterID != "" {
			if anchor, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: afterID}); err == nil {
				parentID := anchor.StringProp("parentId")
				level := max(1, anchor.IntProp("level"))
				order := anchor.IntProp("order") + 1
				if siblings, lerr := d.store.List(ctx, domain.Query{Kind: "task", Limit: 2000}); lerr == nil {
					for _, sib := range siblings {
						if sib.StringProp("parentId") == parentID && sib.IntProp("order") >= order {
							_, _ = d.store.Patch(ctx, sib.Ref(), map[string]any{"order": sib.IntProp("order") + 10})
						}
					}
				}
				cpProps["parentId"] = parentID
				cpProps["level"] = level
				cpProps["order"] = order
			}
		}

		pasted, err := d.store.Create(ctx, kind, "", cpProps)
		if err != nil {
			return Result{}, err
		}
		var pasteParents []domain.Ref
		if kind != "" && id != "" {
			pasteParents = append(pasteParents, domain.Ref{Kind: kind, ID: id})
		}
		if afterID != "" {
			pasteParents = append(pasteParents, domain.Ref{Kind: "task", ID: afterID})
		}
		d.applyInheritedProjects(ctx, pasted, parseStringListArg(args["projectId"]), pasteParents...)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pasted %s: %s", pasted.Kind, pasted.Title()), Data: pasted}, nil

	case "record.undo":
		msg, err := d.store.Undo(ctx)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: msg}, nil

	case "relation.add":
		from := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}
		to := domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		rel, err := d.store.Relate(ctx, from, strArg(args, "edge"), to, nil)
		if err != nil {
			return Result{}, err
		}
		d.syncLanePaneRelation(ctx, from, to, rel.Edge)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Related %s -[%s]-> %s", from, rel.Edge, to), Data: rel}, nil

	case "relation.remove":
		from := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}
		to := domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		edge := strArg(args, "edge")
		if err := d.store.Unrelate(ctx, from, edge, to); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Unrelated %s -[%s]-> %s", from, edge, to)}, nil

	case "record.graph":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		depth := intArg(args, "depth")
		if depth <= 0 {
			depth = 2
		}
		g, err := d.store.ConnectedGraph(ctx, ref, depth)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s: %d direct, %d indirect connected record(s)", ref, len(g.Direct), len(g.Indirect)),
			Data:     g,
		}, nil

	case "relation.list":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rels, err := d.store.Related(ctx, ref, strArg(args, "edge"))
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d relation(s)", len(rels)), Data: rels}, nil

	case "noun.define":
		kind := strings.ToLower(strArg(args, "kind"))
		if kind == "" {
			return Result{}, errors.New("kind is required")
		}
		plural := strArg(args, "plural")
		if plural == "" {
			plural = strings.ToUpper(kind[:1]) + kind[1:] + "s"
		}
		icon := strArg(args, "icon")
		if icon == "" {
			icon = "◆"
		}
		color := strArg(args, "color")
		if color == "" {
			color = "cyan"
		}
		label := strArg(args, "labelProp")
		rec, err := d.store.Upsert(ctx, "noun", kind, map[string]any{
			"title":       plural,
			"labelProp":   label,
			"plural":      plural,
			"icon":        icon,
			"color":       color,
			"minorMode":   strArg(args, "minorMode"),
			"description": strArg(args, "description"),
			"columns":     []string{label, "status"},
			"properties": []map[string]any{
				{"name": label, "type": "string"},
				{"name": "status", "type": "string"},
			},
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Defined noun %q (zero migrations)", kind), Data: rec}, nil

	case "noun.list":
		schemas, err := d.store.NounSchemas(ctx)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d noun(s)", len(schemas)), Data: schemas}, nil

	// --- Tasks ---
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
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d task(s)", len(recs)), Data: recs}, nil

	case "task.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, errors.New("title is required")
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
			"priority": strArg(args, "priority"),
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
			return Result{}, err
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
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created task %s", rec.ID), Data: rec}, nil

	case "task.cycle_status":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, err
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
			return Result{}, err
		}
		if next == "done" && d.taskCascadeDoneEnabled(ctx) {
			if n := d.cascadeTaskDone(ctx, id); n > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> done (+%d subtask(s))", id, n), Data: updated}, nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> %s", id, next), Data: updated}, nil

	case "task.pick_status":
		id := strArg(args, "id")
		status := strArg(args, "status")
		if id == "" || status == "" {
			return Result{ActionID: actionID, Message: "Open status picker", UIEffect: actionID, Meta: args}, nil
		}
		if status == "done" && d.taskCascadeDoneEnabled(ctx) {
			return d.Execute(ctx, "task.complete", map[string]any{"id": id, "cascadeSubtasks": true})
		}
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "task", ID: id}, "status", status)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", rec.Title(), status), Data: rec}, nil

	case "task.pick_priority":
		id := strArg(args, "id")
		prio := strArg(args, "priority")
		if id == "" || prio == "" {
			return Result{ActionID: actionID, Message: "Open priority picker", UIEffect: actionID, Meta: args}, nil
		}
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "task", ID: id}, "priority", prio)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s -> %s", rec.Title(), prio), Data: rec}, nil

	case "task.complete":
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
		msg := fmt.Sprintf("Completed %s", updated.Title())
		if cascaded > 0 {
			msg = fmt.Sprintf("Completed %s (+%d subtask(s))", updated.Title(), cascaded)
		}
		return Result{ActionID: actionID, Message: msg, Data: updated}, nil

	case "task.tree":
		id := strArg(args, "id")
		tree, err := d.store.TaskTree(ctx, id)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Task tree for %s (%d items)", id, len(tree)),
			Data:     map[string]any{"tasks": tree, "prompt": store.FormatTaskTreePrompt(tree)},
		}, nil

	case "task.add_subtask":
		parentID := strArg(args, "id")
		parent, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: parentID})
		if err != nil {
			return Result{}, err
		}
		title := strArg(args, "title")
		level := parent.IntProp("level") + 1
		if level < 2 {
			level = 2
		}
		subProps := map[string]any{
			"title":    title,
			"status":   "todo",
			"priority": parent.StringProp("priority"),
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
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, sub.Ref(), "child_of", parent.Ref(), nil)
		d.applyInheritedProjects(ctx, sub, parseStringListArg(args["projectId"]), parent.Ref())
		if fresh, ferr := d.store.Get(ctx, sub.Ref()); ferr == nil {
			sub = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Added subtask %s under %s", sub.ID, parentID), Data: sub}, nil

	case "task.indent":
		id := strArg(args, "id")
		all, err := d.store.List(ctx, domain.Query{Kind: "task"})
		if err != nil {
			return Result{}, err
		}
		byID := make(map[string]domain.Record, len(all))
		for _, t := range all {
			byID[t.ID] = t
		}
		cur, ok := byID[id]
		if !ok {
			return Result{}, store.ErrNotFound
		}
		curParent := cur.StringProp("parentId")
		if curParent != "" {
			if _, exists := byID[curParent]; !exists {
				curParent = ""
			}
		}
		// Find cur's immediately preceding sibling under the same parent in true visual order.
		sibs := orderedTaskChildren(all, byID, curParent)
		curPos := -1
		for i, s := range sibs {
			if s.ID == cur.ID {
				curPos = i
				break
			}
		}
		if curPos <= 0 {
			return Result{ActionID: actionID, Message: "Cannot indent: no previous sibling"}, nil
		}
		prevSib := sibs[curPos-1]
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

		// Append cur as the LAST child of prevSib so cur stays on the EXACT same visual row!
		prevKids := orderedTaskChildren(all, byID, prevSib.ID)
		newOrder := 10
		for _, k := range prevKids {
			if o := k.IntProp("order"); o >= newOrder {
				newOrder = o + 10
			}
		}
		updated, err := d.store.Patch(ctx, cur.Ref(), map[string]any{
			"parentId": prevSib.ID,
			"level":    newLevel,
			"order":    newOrder,
		})
		if err != nil {
			return Result{}, err
		}
		if deltaLevel != 0 {
			shiftDescendantLevels(ctx, d.store, cur.ID, deltaLevel)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Indented %s under %s", cur.Title(), prevSib.Title()), Data: updated}, nil

	case "task.outdent":
		id := strArg(args, "id")
		all, err := d.store.List(ctx, domain.Query{Kind: "task"})
		if err != nil {
			return Result{}, err
		}
		byID := make(map[string]domain.Record, len(all))
		for _, t := range all {
			byID[t.ID] = t
		}
		cur, ok := byID[id]
		if !ok {
			return Result{}, store.ErrNotFound
		}
		pid := cur.StringProp("parentId")
		parent, hasParent := byID[pid]
		if pid == "" || !hasParent {
			return Result{ActionID: actionID, Message: "Already a top-level task"}, nil
		}
		grandparentID := parent.StringProp("parentId")
		if grandparentID != "" {
			if _, exists := byID[grandparentID]; !exists {
				grandparentID = ""
			}
		}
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
		// Adopting them as trailing children of cur keeps BOTH cur AND every following
		// sibling on their EXACT same visual row & indentation level (Workflowy/Logseq invariant)!
		parentKids := orderedTaskChildren(all, byID, parent.ID)
		var afterSibs []domain.Record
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
					return Result{}, err
				}
			} else if k.IntProp("order") != ord {
				_, _ = d.store.SetProperty(ctx, k.Ref(), "order", ord)
			}
		}

		// Attach any following siblings as trailing children of cur (same row, same level!).
		if len(afterSibs) > 0 {
			curKids := orderedTaskChildren(all, byID, cur.ID)
			nextOrd := 10
			for _, k := range curKids {
				if o := k.IntProp("order"); o >= nextOrd {
					nextOrd = o + 10
				}
			}
			for _, sib := range afterSibs {
				_, _ = d.store.Patch(ctx, sib.Ref(), map[string]any{
					"parentId": cur.ID,
					"level":    newLevel + 1,
					"order":    nextOrd,
				})
				nextOrd += 10
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Outdented %s to level %d", cur.Title(), newLevel), Data: updated}, nil

	case "task.mark_today":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, err
		}
		today := time.Now().Local().Format("2006-01-02")
		remaining, hadInHist := removeDate(rec.Props["todayHistory"], today)
		if rec.StringProp("todayDate") == today || hadInHist {
			nextDate := ""
			if len(remaining) > 0 {
				nextDate = remaining[len(remaining)-1]
			}
			updated, err := d.store.Patch(ctx, rec.Ref(), map[string]any{
				"todayDate":    nextDate,
				"todayHistory": remaining,
			})
			if err != nil {
				return Result{}, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed %s from Today (%s)", rec.Title(), today), Data: updated}, nil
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
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Marked %s for Today (%s)", rec.Title(), today), Data: updated}, nil

	case "task.rollover_today":
		id := strArg(args, "id")
		orig, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, err
		}
		today := time.Now().Format("2006-01-02")
		cpProps := orig.Clone().Props
		cpProps["todayDate"] = today
		cpProps["todayHistory"] = appendUniqueDate(cpProps["todayHistory"], today)
		cpProps["rolledOverFrom"] = orig.ID
		cpProps["status"] = "todo"
		promoted, err := d.store.Create(ctx, "task", "", cpProps)
		if err != nil {
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, promoted.Ref(), "rolled_over_from", orig.Ref(), nil)
		d.applyInheritedProjects(ctx, promoted, nil, orig.Ref())
		return Result{ActionID: actionID, Message: fmt.Sprintf("Rolled over %s -> %s for %s (history preserved)", orig.ID, promoted.ID, today), Data: promoted}, nil

	case "task.fold", "task.hub_compose", "task.hub_pick_target", "task.hub_cycle_view", "task.hub_cycle_tab", "task.hub_toggle_split", "task.hub_toggle_dock",
		"task.hub_cycle_lane_scope", "task.hub_cycle_tag", "task.hub_custom_view":
		spec, _ := d.catalog.Get(actionID)
		return Result{ActionID: actionID, Message: spec.Title, UIEffect: actionID, Meta: args}, nil

	case "task.hub_create_tag_view":
		rawTags := normalizeScopeTags(parseStringListArg(args["tags"]))
		if len(rawTags) == 0 {
			spec, _ := d.catalog.Get(actionID)
			return Result{ActionID: actionID, Message: spec.Title, UIEffect: actionID, Meta: args}, nil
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
			return Result{}, err
		}
		res.UIEffect = actionID
		return res, nil

	case "task.send_prompt":
		return d.sendTaskPrompt(ctx, args)

	case "task.assign":
		return d.dispatchTaskAssign(ctx, actionID, args)

	case "task.dispatch_agent":
		id := strArg(args, "id")
		tree, err := d.store.TaskTree(ctx, id)
		if err != nil {
			return Result{}, err
		}
		taskRec := tree[0]
		harness := strArg(args, "harness")
		if harness == "" {
			harness = taskRec.StringProp("harness")
		}
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		prompt := strArg(args, "prompt")
		treeBlock := store.FormatTaskTreePrompt(tree)
		if prompt == "" {
			prompt = "Work through the current task and all of its subtasks and mark each subtask done via bright/MCP as you finish it:\n\n" + treeBlock
		} else {
			prompt = prompt + "\n\n" + treeBlock
		}
		cwd := strArg(args, "cwd")
		if cwd == "" {
			cwd = taskRec.StringProp("cwd")
		}
		projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(args["projectId"]), taskRec.Ref())
		spawnArgs := map[string]any{
			"harness": harness,
			"title":   fmt.Sprintf("%s · %s", taskRec.Title(), harness),
			"cwd":     cwd,
			"taskId":  taskRec.ID,
		}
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
			return Result{}, err
		}
		_, _ = d.store.SetProperty(ctx, taskRec.Ref(), "status", "in_progress")
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Dispatched %s for %s (+%d subtasks)", harness, taskRec.ID, len(tree)-1),
			Data:     spawnRes.Data,
			UIEffect: "focus_agents",
		}, nil

	case "task.run_pipeline":
		id := strArg(args, "id")
		pipeID := strArg(args, "pipelineId")
		if pipeID == "" {
			pipes, err := d.store.List(ctx, domain.Query{Kind: "pipeline", Filters: map[string]string{"taskId": id}})
			if err != nil {
				return Result{}, err
			}
			if len(pipes) == 0 {
				allPipes, _ := d.store.List(ctx, domain.Query{Kind: "pipeline"})
				if len(allPipes) == 0 {
					return Result{}, errors.New("no reusable pipelines defined yet — create one on the Pipelines page")
				}
				pipes = allPipes[:1]
			}
			pipeID = pipes[0].ID
		}
		return d.Execute(ctx, "pipeline.run", map[string]any{"id": pipeID, "taskId": id})

	// --- Panes & Multiplexer ---
	case "pane.list":
		if d.mux != nil {
			live := d.mux.List()
			if len(live) > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("%d live pane(s)", len(live)), Data: live}, nil
			}
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: "pane"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pane(s)", len(recs)), Data: recs}, nil

	case "pane.spawn":
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		title := strArg(args, "title")
		cmdOverride := strArg(args, "command")
		cwd := strArg(args, "cwd")
		taskID := strArg(args, "taskId")
		laneID := strings.TrimSpace(strArg(args, "laneId"))
		parentID := strings.TrimSpace(strArg(args, "parentId"))
		orchestratorPaneID := strings.TrimSpace(strArg(args, "orchestratorPaneId"))
		if orchestratorPaneID == "" && parentID != "" {
			orchestratorPaneID = parentID
		}
		if orchestratorPaneID == "" {
			orchestratorPaneID = d.currentStorePaneID(ctx)
		}
		if parentID == "" && orchestratorPaneID != "" {
			parentID = orchestratorPaneID
		}
		prompt := strArg(args, "prompt")
		skipLaneWarn := boolArg(args, "_skipLaneWarn", false)

		var parentRefs []domain.Ref
		if taskID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: taskID})
		}
		if laneID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "lane", ID: laneID})
		}
		if parentID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: parentID})
		}
		projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(args["projectId"]), parentRefs...)
		primaryProj := ""
		if len(projIDs) > 0 {
			primaryProj = projIDs[0]
		}
		if cwd == "" && len(projIDs) > 0 {
			cwd = d.projectDefaultCwd(ctx, projIDs)
		}

		var paneRec domain.Record
		if d.mux != nil {
			var hSpec *mux.HarnessSpec
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); err == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
			info, err := d.mux.Spawn(mux.SpawnOptions{
				Title:         title,
				Harness:       harness,
				HarnessSpec:   hSpec,
				Command:       cmdOverride,
				Cwd:           cwd,
				TaskID:        taskID,
				LaneID:        laneID,
				ProjectID:     primaryProj,
				InitialPrompt: prompt,
			})
			if err != nil {
				return Result{}, err
			}
			paneProps := map[string]any{
				"title":     info.Title,
				"harness":   info.Harness,
				"model":     info.Model,
				"runStatus": info.Status,
				"command":   info.Command,
				"cwd":       info.Cwd,
				"taskId":    taskID,
			}
			if laneID != "" {
				paneProps["laneId"] = laneID
			}
			if primaryProj != "" {
				paneProps["projectId"] = primaryProj
			}
			if parentID != "" {
				paneProps["parentId"] = parentID
			}
			paneRec, err = d.store.Upsert(ctx, "pane", info.ID, paneProps)
			if err != nil {
				return Result{}, err
			}
		} else {
			h := mux.BuiltinHarness(harness)
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); err == nil {
				h = mux.HarnessFromRecord(rec)
			}
			if title == "" {
				title = h.Title
			}
			var err error
			paneProps := map[string]any{
				"title":     title,
				"harness":   harness,
				"model":     h.Model,
				"runStatus": "idle",
				"command":   h.Binary,
				"cwd":       cwd,
				"taskId":    taskID,
			}
			if laneID != "" {
				paneProps["laneId"] = laneID
			}
			if primaryProj != "" {
				paneProps["projectId"] = primaryProj
			}
			if parentID != "" {
				paneProps["parentId"] = parentID
			}
			paneRec, err = d.store.Create(ctx, "pane", "", paneProps)
			if err != nil {
				return Result{}, err
			}
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeWorksOn, domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		d.applyInheritedProjects(ctx, paneRec, projIDs)
		paneRec = d.syncPaneLaneGraph(ctx, paneRec, laneID, orchestratorPaneID)
		if prompt != "" {
			turnProps := map[string]any{
				"role":    "user",
				"status":  "working",
				"harness": harness,
				"prompt":  prompt,
				"paneId":  paneRec.ID,
				"taskId":  taskID,
				"unread":  true,
			}
			if lid := strings.TrimSpace(paneRec.StringProp("laneId")); lid != "" {
				turnProps["laneId"] = lid
			}
			turnRec, err := d.store.Create(ctx, "turn", "", turnProps)
			if err != nil {
				return Result{}, fmt.Errorf("record feed turn for %s: %w", paneRec.ID, err)
			}
			d.applyInheritedProjects(ctx, turnRec, projIDs, paneRec.Ref())
		}
		warnings := d.paneSoftWarnings(ctx, paneRec, skipLaneWarn)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Spawned %s (%s)", paneRec.ID, harness), Data: paneRec, Warnings: warnings}, nil

	case "pane.run_shell":
		cmdText := strings.TrimSpace(strArg(args, "command"))
		if cmdText == "" {
			cmdText = strings.TrimSpace(strArg(args, "prompt"))
		}
		if cmdText == "" {
			return Result{}, errors.New("command is required")
		}
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			firstLine := strings.TrimSpace(strings.SplitN(cmdText, "\n", 2)[0])
			if r := []rune(firstLine); len(r) > 36 {
				firstLine = string(r[:36]) + "…"
			}
			title = firstLine
		}
		spawnArgs := map[string]any{
			"harness":       "shell",
			"title":         title,
			"prompt":        cmdText,
			"_skipLaneWarn": true,
		}
		if cwd := strings.TrimSpace(strArg(args, "cwd")); cwd != "" {
			spawnArgs["cwd"] = cwd
		}
		if taskID := strings.TrimSpace(strArg(args, "taskId")); taskID != "" {
			spawnArgs["taskId"] = taskID
		}
		if laneID := strings.TrimSpace(strArg(args, "laneId")); laneID != "" {
			spawnArgs["laneId"] = laneID
		}
		if projectID := strings.TrimSpace(strArg(args, "projectId")); projectID != "" {
			spawnArgs["projectId"] = projectID
		}
		if parentID := strings.TrimSpace(strArg(args, "parentId")); parentID != "" {
			spawnArgs["parentId"] = parentID
		}
		res, err := d.Execute(ctx, "pane.spawn", spawnArgs)
		if err != nil {
			return Result{}, err
		}
		res.ActionID = actionID
		return res, nil

	case "command.create":
		title := strings.TrimSpace(strArg(args, "title"))
		cmdText := strings.TrimSpace(strArg(args, "command"))
		if title == "" {
			return Result{}, errors.New("title is required")
		}
		if cmdText == "" {
			return Result{}, errors.New("command is required")
		}
		props := map[string]any{
			"title":   title,
			"command": cmdText,
			"starred": boolArg(args, "starred", false),
		}
		if cwd := strings.TrimSpace(strArg(args, "cwd")); cwd != "" {
			props["cwd"] = cwd
		}
		if desc := strings.TrimSpace(strArg(args, "description")); desc != "" {
			props["description"] = desc
		}
		taskID := strings.TrimSpace(strArg(args, "taskId"))
		if taskID != "" {
			props["taskId"] = taskID
		}
		projectID := strings.TrimSpace(strArg(args, "projectId"))
		if projectID != "" {
			props["projectId"] = projectID
		}
		rec, err := d.store.Create(ctx, "command", "", props)
		if err != nil {
			return Result{}, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(projectID), domain.Ref{Kind: "task", ID: taskID})
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Saved command %s (%s)", rec.Title(), rec.ID), Data: rec}, nil

	case "command.list", "command.pick":
		recs, err := d.store.List(ctx, domain.Query{Kind: "command", Limit: 500})
		if err != nil {
			return Result{}, err
		}
		starredOnly := actionID == "command.pick" || boolArg(args, "starredOnly", false)
		out := make([]domain.Record, 0, len(recs))
		for _, rec := range recs {
			if rec.BoolProp("archived") {
				continue
			}
			if starredOnly && !rec.BoolProp("starred") {
				continue
			}
			out = append(out, rec)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d command(s)", len(out)), Data: out}, nil

	case "command.run":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{}, errors.New("command id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "command", ID: id})
		if err != nil {
			return Result{}, err
		}
		cmdText := strings.TrimSpace(rec.StringProp("command"))
		if cmdText == "" {
			return Result{}, fmt.Errorf("command %q has empty command text", rec.Title())
		}
		runArgs := map[string]any{
			"command": cmdText,
			"title":   rec.Title(),
		}
		if cwd := cmp.Or(strings.TrimSpace(strArg(args, "cwd")), strings.TrimSpace(rec.StringProp("cwd"))); cwd != "" {
			runArgs["cwd"] = cwd
		}
		if taskID := cmp.Or(strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(rec.StringProp("taskId"))); taskID != "" {
			runArgs["taskId"] = taskID
		}
		if projectID := cmp.Or(strings.TrimSpace(strArg(args, "projectId")), strings.TrimSpace(rec.StringProp("projectId"))); projectID != "" {
			runArgs["projectId"] = projectID
		} else if pids := d.projectsOfRecord(ctx, rec.Ref()); len(pids) > 0 {
			runArgs["projectId"] = pids[0]
		}
		if parentID := strings.TrimSpace(strArg(args, "parentId")); parentID != "" {
			runArgs["parentId"] = parentID
		}
		res, err := d.Execute(ctx, "pane.run_shell", runArgs)
		if err != nil {
			return Result{}, err
		}
		res.ActionID = actionID
		return res, nil

	case "page.create":
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			return Result{}, errors.New("title is required")
		}
		pageKind := strings.ToLower(strings.TrimSpace(strArg(args, "kind")))
		if pageKind == "" {
			if args["blocks"] != nil {
				pageKind = "blocks"
			} else {
				pageKind = "markdown"
			}
		}
		if pageKind != "markdown" && pageKind != "blocks" {
			return Result{}, fmt.Errorf("unsupported page kind %q (expected markdown or blocks)", pageKind)
		}
		props := map[string]any{
			"title":    title,
			"pageKind": pageKind,
			"summary":  strings.TrimSpace(strArg(args, "summary")),
			"body":     strArg(args, "body"),
			"pinned":   boolArg(args, "pinned", false),
			"unread":   true,
		}
		if rawBlocks, has := args["blocks"]; has && rawBlocks != nil {
			props["blocks"] = parseBlocksArg(rawBlocks)
		}
		slug := strings.TrimSpace(strArg(args, "slug"))
		if slug != "" {
			props["slug"] = slug
		}
		taskID := cmp.Or(strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")))
		if taskID != "" {
			props["taskId"] = taskID
		}
		if projectID := strings.TrimSpace(strArg(args, "projectId")); projectID != "" {
			props["projectId"] = projectID
		}
		paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
		if paneID != "" {
			props["paneId"] = paneID
		}
		var (
			rec domain.Record
			err error
		)
		if slug != "" {
			rec, err = d.store.Upsert(ctx, "page", slug, props)
		} else {
			rec, err = d.store.Create(ctx, "page", "", props)
		}
		if err != nil {
			return Result{}, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		if paneID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "produced_by", domain.Ref{Kind: "pane", ID: paneID}, nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]),
			domain.Ref{Kind: "task", ID: taskID},
			domain.Ref{Kind: "pane", ID: paneID},
		)
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created page %s (%s)", rec.Title(), rec.ID), Data: rec, UIEffect: "page.open"}, nil

	case "page.update":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{}, errors.New("page id is required")
		}
		patch := map[string]any{}
		for _, k := range []string{"title", "body", "summary"} {
			if raw, has := args[k]; has && raw != nil {
				patch[k] = domain.FormatValue(raw)
			}
		}
		if raw, has := args["kind"]; has && raw != nil {
			patch["pageKind"] = domain.FormatValue(raw)
		}
		if rawBlocks, has := args["blocks"]; has && rawBlocks != nil {
			patch["blocks"] = parseBlocksArg(rawBlocks)
		}
		for _, k := range []string{"pinned", "unread"} {
			if raw, has := args[k]; has && raw != nil {
				patch[k] = boolArg(args, k, false)
			}
		}
		rec, err := d.store.Patch(ctx, domain.Ref{Kind: "page", ID: id}, patch)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Updated page %s (%s)", rec.Title(), rec.ID), Data: rec}, nil

	case "page.list":
		recs, err := d.store.List(ctx, domain.Query{Kind: "page", Limit: 500})
		if err != nil {
			return Result{}, err
		}
		taskFilter := strings.TrimSpace(strArg(args, "taskId"))
		projFilter := strings.TrimSpace(strArg(args, "projectId"))
		pinnedOnly := boolArg(args, "pinnedOnly", false)
		out := make([]domain.Record, 0, len(recs))
		for _, rec := range recs {
			if rec.BoolProp("archived") {
				continue
			}
			if pinnedOnly && !rec.BoolProp("pinned") {
				continue
			}
			if taskFilter != "" && rec.StringProp("taskId") != taskFilter {
				continue
			}
			if projFilter != "" && rec.StringProp("projectId") != projFilter {
				continue
			}
			out = append(out, rec)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d page(s)", len(out)), Data: out}, nil

	case "page.open":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{ActionID: actionID, Message: "Open custom pages picker", UIEffect: "page.open"}, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: id})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Opened page %s", rec.Title()), Data: rec, UIEffect: "page.open"}, nil

	case "web.open":
		url := strings.TrimSpace(strArg(args, "url"))
		if url == "" && d.mux != nil {
			type webURLProvider interface{ WebURL() string }
			if wp, ok := d.mux.(webURLProvider); ok {
				url = strings.TrimSpace(wp.WebURL())
			}
		}
		if url != "" {
			openExternalAsync(url)
			return Result{ActionID: actionID, Message: "Opened Web UI -> " + url, Data: map[string]any{"url": url}, UIEffect: "web.open"}, nil
		}
		return Result{ActionID: actionID, Message: "Web UI not running (run `bright web open` or `bright web serve`)", UIEffect: "web.open"}, nil

	case "agent.event":
		paneID := strArg(args, "pane")
		state := strArg(args, "state")
		summary := strArg(args, "summary")
		if paneID == "" || state == "" {
			return Result{}, errors.New("pane and state are required")
		}
		_, _ = d.store.Upsert(ctx, "pane", paneID, map[string]any{"runStatus": state})
		newest, _ := d.store.SettleTurns(ctx, paneID)
		if tr, ok := newest[paneID]; ok {
			if state == "idle" {
				state = "done" // an agent that reports idle has finished its turn
			}
			patch := map[string]any{"status": domain.TurnStatus(tr.StringProp("status"), state, 0)}
			if summary != "" {
				patch["response"] = summary
			}
			_, _ = d.store.Patch(ctx, tr.Ref(), patch)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Agent %s -> %s", paneID, state)}, nil

	case "pane.send":
		id := strArg(args, "id")
		text := strArg(args, "text")
		if id == "" || text == "" {
			return Result{}, errors.New("id and text are required")
		}
		submit := boolArg(args, "submit", true)
		if d.mux != nil {
			if err := d.mux.SendLine(id, text, submit); err != nil {
				return Result{}, err
			}
		}
		paneRec, _ := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		turnRec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    "user",
			"status":  "working",
			"harness": paneRec.StringProp("harness"),
			"prompt":  text,
			"paneId":  id,
			"taskId":  paneRec.StringProp("taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, fmt.Errorf("record feed turn for %s: %w", id, err)
		}
		d.applyInheritedProjects(ctx, turnRec, nil,
			domain.Ref{Kind: "pane", ID: id},
			domain.Ref{Kind: "task", ID: paneRec.StringProp("taskId")},
		)
		AutoTagAndSummarizeOutgoing(ctx, d.store, turnRec.ID, paneRec.StringProp("taskId"), id)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Sent prompt to %s", id), Data: turnRec}, nil

	case "pane.snapshot":
		id := strArg(args, "id")
		if d.mux == nil {
			return Result{}, errors.New("no live multiplexer in headless CLI invocation")
		}
		txt, err := d.mux.SnapshotText(id)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Snapshot of %s (%d bytes)", id, len(txt)), Data: txt}, nil

	case "pane.copy_mode":
		id := strArg(args, "id")
		var txt string
		if id != "" && d.mux != nil {
			if t, err := d.mux.SnapshotText(id); err == nil {
				txt = t
			}
		}
		return Result{ActionID: actionID, Message: "Copy mode " + cmp.Or(id, "active pane"), Data: txt, UIEffect: "copy_mode"}, nil

	case "pane.stop":
		id := strArg(args, "id")
		if d.mux != nil {
			_ = d.mux.Close(id)
		}
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pane", ID: id}, "runStatus", "exited")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & closed pane %s", id), Data: rec}, nil

	case "pane.assign_task":
		id := strArg(args, "id")
		taskID := strArg(args, "taskId")
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pane", ID: id}, "taskId", taskID)
		if err != nil {
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, rec.Ref(), "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		for _, pid := range d.projectsOfRecord(ctx, domain.Ref{Kind: "task", ID: taskID}) {
			_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, domain.Ref{Kind: "project", ID: pid}, nil)
			d.inheritPaneCwdToProject(ctx, rec, domain.Ref{Kind: "project", ID: pid})
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> task:%s", id, taskID), Data: rec}, nil

	// --- Feed Turns ---
	case "turn.create":
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		rec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    strArg(args, "role"),
			"status":  strArg(args, "status"),
			"harness": harness,
			"prompt":  strArg(args, "prompt"),
			"paneId":  strArg(args, "paneId"),
			"taskId":  strArg(args, "taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]),
			domain.Ref{Kind: "pane", ID: strArg(args, "paneId")},
			domain.Ref{Kind: "task", ID: strArg(args, "taskId")},
		)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created turn %s", rec.ID), Data: rec}, nil

	case "turn.reply":
		id := strArg(args, "id")
		text := strArg(args, "text")
		orig, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		if strings.TrimSpace(text) == "" {
			return Result{}, errors.New("reply text is required (never sends fabricated filler)")
		}
		paneID := orig.StringProp("paneId")
		harness := orig.StringProp("harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		var spawnedNew bool
		if d.mux != nil {
			if paneID != "" {
				if pInfo, ok := d.mux.Get(paneID); ok && pInfo.Alive {
					if err := d.mux.SendLine(paneID, text, true); err != nil {
						return Result{}, err
					}
				} else {
					paneID = ""
				}
			}
			if paneID == "" {
				spRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
					"harness": harness,
					"taskId":  orig.StringProp("taskId"),
					"prompt":  text,
				})
				if err != nil {
					return Result{}, err
				}
				if pRec, ok := spRes.Data.(domain.Record); ok {
					paneID = pRec.ID
					spawnedNew = true
				}
			}
		}
		var replyRec domain.Record
		if spawnedNew && paneID != "" {
			if turns, lerr := d.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}}); lerr == nil && len(turns) > 0 {
				replyRec = turns[0]
			}
		}
		if replyRec.ID == "" {
			replyRec, err = d.store.Create(ctx, "turn", "", map[string]any{
				"role":    "user",
				"status":  "working",
				"harness": harness,
				"prompt":  text,
				"paneId":  paneID,
				"taskId":  orig.StringProp("taskId"),
				"unread":  true,
			})
			if err != nil {
				return Result{}, err
			}
		}
		_, _ = d.store.Relate(ctx, replyRec.Ref(), "replies_to", orig.Ref(), nil)
		d.applyInheritedProjects(ctx, replyRec, nil, orig.Ref(), domain.Ref{Kind: "pane", ID: paneID}, domain.Ref{Kind: "task", ID: orig.StringProp("taskId")})
		AutoTagAndSummarizeOutgoing(ctx, d.store, replyRec.ID, orig.StringProp("taskId"), paneID)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s -> %s", id, replyRec.ID), Data: replyRec}, nil

	case "turn.toggle_read":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("unread")
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "unread", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Turn %s unread=%v", id, next), Data: updated}, nil

	case "turn.toggle_star":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("starred")
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "starred", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Turn %s starred=%v", id, next), Data: updated}, nil

	case "turn.summarize":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		var tail []string
		if strings.TrimSpace(rec.StringProp("response")) == "" && d.mux != nil {
			if pid := rec.StringProp("paneId"); pid != "" {
				tail, _ = d.mux.RecentLines(pid, 8)
			}
		}
		summary := domain.BuildTurnSummary(rec, tail)
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "summary", summary)
		if err != nil {
			return Result{}, err
		}
		if pid := rec.StringProp("paneId"); pid != "" {
			_, _, _ = UpsertPaneSummaryReport(ctx, d.store, pid)
		}
		return Result{ActionID: actionID, Message: "Summarized " + id, Data: updated}, nil

	// --- Pipelines ---
	case "pipeline.list":
		recs, err := d.store.List(ctx, domain.Query{Kind: "pipeline"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pipeline(s)", len(recs)), Data: recs}, nil

	case "pipeline.run":
		id := strArg(args, "id")
		taskID := strArg(args, "taskId")
		if d.pipeline == nil {
			return Result{}, errors.New("pipeline engine not configured")
		}
		runRec, err := d.pipeline.RunForTask(ctx, id, taskID)
		if err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, runRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pipeline", ID: id})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pipeline %s -> %s (%s)", id, runRec.StringProp("status"), runRec.ID), Data: runRec}, nil

	case "pipeline.status":
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: strArg(args, "runId")})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Run %s: %s", runRec.ID, runRec.StringProp("status")), Data: runRec}, nil

	case "pipeline.advance":
		if d.pipeline == nil {
			return Result{}, errors.New("pipeline engine not configured")
		}
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 10}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, errors.New("no active pipeline run waiting to advance")
		}
		if !d.pipeline.Advance(runID, strArg(args, "note")) {
			return Result{}, fmt.Errorf("run %s is not currently waiting in this session", runID)
		}
		return Result{ActionID: actionID, Message: "Advanced pipeline run " + runID}, nil

	case "pipeline.cancel":
		if d.pipeline == nil {
			return Result{}, errors.New("pipeline engine not configured")
		}
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 10}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" || st == "paused" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, errors.New("no active pipeline run to cancel")
		}
		if !d.pipeline.Cancel(runID) {
			return Result{}, fmt.Errorf("run %s is not currently active in this session", runID)
		}
		return Result{ActionID: actionID, Message: "Cancelled pipeline run " + runID}, nil

	case "pipeline.pause":
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 20}); err == nil {
				for _, r := range runs {
					st := r.StringProp("status")
					if st == "running" || st == "needs_input" || st == "queued" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, errors.New("no active pipeline run to pause")
		}
		paused := false
		if pauser, ok := d.pipeline.(pipeline.Pauser); ok && pauser != nil {
			paused = pauser.Pause(runID)
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			if paused {
				return Result{ActionID: actionID, Message: "Paused pipeline run " + runID}, nil
			}
			return Result{}, err
		}
		if !paused {
			st := runRec.StringProp("status")
			if st != "running" && st != "needs_input" && st != "queued" && st != "paused" {
				return Result{}, fmt.Errorf("run %s cannot be paused from status %q", runID, st)
			}
			if st != "paused" {
				runRec, err = d.store.Patch(ctx, runRec.Ref(), map[string]any{
					"status":  "paused",
					"summary": "Paused — press P or run pipeline.resume to continue",
				})
				if err != nil {
					return Result{}, err
				}
			}
		}
		return Result{ActionID: actionID, Message: "Paused pipeline run " + runID, Data: runRec}, nil

	case "pipeline.resume":
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 20}); err == nil {
				for _, r := range runs {
					if r.StringProp("status") == "paused" {
						runID = r.ID
						break
					}
				}
			}
		}
		if runID == "" {
			return Result{}, errors.New("no paused pipeline run to resume")
		}
		resumed := false
		if pauser, ok := d.pipeline.(pipeline.Pauser); ok && pauser != nil {
			resumed = pauser.Resume(runID)
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			if resumed {
				return Result{ActionID: actionID, Message: "Resumed pipeline run " + runID}, nil
			}
			return Result{}, err
		}
		if !resumed {
			if st := runRec.StringProp("status"); st != "paused" {
				return Result{}, fmt.Errorf("run %s is not paused (status=%q)", runID, st)
			}
			runRec, err = d.store.Patch(ctx, runRec.Ref(), map[string]any{
				"status":  "running",
				"summary": "Resumed pipeline run...",
			})
			if err != nil {
				return Result{}, err
			}
		}
		return Result{ActionID: actionID, Message: "Resumed pipeline run " + runID, Data: runRec}, nil

	case "pipeline.open_pane":
		runID := strArg(args, "runId")
		if runID == "" {
			if runs, err := d.store.List(ctx, domain.Query{Kind: "run", Limit: 1}); err == nil && len(runs) > 0 {
				runID = runs[0].ID
			}
		}
		if runID == "" {
			return Result{}, errors.New("no pipeline run selected")
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			return Result{}, err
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
			return Result{}, fmt.Errorf("run %s has no live agent pane yet", runID)
		}
		return Result{
			ActionID: actionID,
			Message:  "Opened pipeline pane " + paneID,
			Data:     map[string]any{"paneId": paneID, "runId": runID},
			UIEffect: "focus_agents",
		}, nil

	case "pipeline.complete_step":
		runID := strArg(args, "runId")
		if runID == "" {
			runID = strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID"))
		}
		stepID := strArg(args, "stepId")
		if stepID == "" {
			stepID = strings.TrimSpace(os.Getenv("BRIGHT_STEP_ID"))
		}
		paneID := strArg(args, "paneId")
		if paneID == "" {
			paneID = strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID"))
		}
		token := strArg(args, "token")
		if token == "" {
			token = strings.TrimSpace(os.Getenv("BRIGHT_STEP_TOKEN"))
		}
		status := strArg(args, "status")
		if status == "" {
			status = "passed"
		}
		summary := strArg(args, "summary")
		if runID == "" || stepID == "" {
			return Result{}, errors.New("runId and stepId are required (pass args or inherit BRIGHT_RUN_ID / BRIGHT_STEP_ID)")
		}
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			return Result{}, fmt.Errorf("unknown pipeline run %q: %w", runID, err)
		}
		// Verify step identity, pane ID, and per-step token against the run's stepLogs.
		logs := pipeline.ParseStepLogs(runRec)
		var matched *pipeline.StepResult
		for i := range logs {
			if logs[i].ID == stepID {
				matched = &logs[i]
				break
			}
		}
		if matched == nil {
			return Result{}, fmt.Errorf("step %q not found on run %q", stepID, runID)
		}
		if matched.Token != "" && token != matched.Token {
			return Result{}, fmt.Errorf("invalid step token for run %s step %s", runID, stepID)
		}
		if matched.PaneID != "" && paneID != "" && paneID != matched.PaneID {
			return Result{}, fmt.Errorf("paneId %q does not match active step pane %q", paneID, matched.PaneID)
		}
		sigID := pipeline.StepSignalID(runID, stepID)
		reportedArtifacts := pipeline.ParseArtifactPaths(args["artifacts"])
		registeredArtifacts := pipeline.RegisterArtifacts(ctx, d.store, runID, runRec.StringProp("taskId"), paneID, stepID, reportedArtifacts)
		sigRec, err := d.store.Upsert(ctx, "step_signal", sigID, map[string]any{
			"title":       fmt.Sprintf("Step %s (%s)", stepID, status),
			"runId":       runID,
			"stepId":      stepID,
			"paneId":      paneID,
			"token":       token,
			"status":      status,
			"summary":     summary,
			"artifacts":   registeredArtifacts,
			"completedAt": time.Now().UTC().Format(time.RFC3339),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Recorded %s completion for run %s step %s (%d artifact(s))", status, runID, stepID, len(registeredArtifacts)),
			Data:     sigRec,
		}, nil

	case "pipeline.report_artifact", "worktree.register", "worktree.cleanup", "pr.create", "pr.babysit":
		return d.dispatchWorktreeAction(ctx, actionID, args)

	case "verb.list", "verb.create", "verb.run", "verb.validate":
		return d.dispatchVerbAction(ctx, actionID, args)

	case "rule.create_guided", "rule.toggle", "rule.test":
		return d.dispatchRuleAction(ctx, actionID, args)

	// --- Element-Specific Minor Mode Handlers (PR, Slack, Video, Link, Doc, Snippet, Question, Step, Schedule, Pomodoro) ---
	case "pr.diff":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		repo := rec.StringProp("repo")
		num := rec.StringProp("number")
		if os.Getenv("BRIGHT_NO_EXEC") != "1" && repo != "" && num != "" {
			if ghBin, err := exec.LookPath("gh"); err == nil {
				cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				out, err := exec.CommandContext(cmdCtx, ghBin, "pr", "diff", num, "-R", repo, "--stat").CombinedOutput()
				if err == nil && len(bytes.TrimSpace(out)) > 0 {
					diffTxt := strings.TrimSpace(string(out))
					_, _ = d.store.SetProperty(ctx, rec.Ref(), "diffStat", diffTxt)
					return Result{ActionID: actionID, Message: fmt.Sprintf("PR #%s diff loaded (%d bytes)", num, len(diffTxt)), Data: diffTxt}, nil
				}
			}
		}
		msg := fmt.Sprintf("PR #%s (%s) on branch %s · checks=%s", num, repo, rec.StringProp("branch"), rec.StringProp("checks"))
		return Result{ActionID: actionID, Message: msg, Data: rec}, nil

	case "pr.review":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		prompt := fmt.Sprintf("Review PR #%s (%s): %s [%s]", rec.StringProp("number"), rec.StringProp("repo"), rec.Title(), rec.StringProp("url"))
		if d.mux != nil {
			spRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
				"harness": harness,
				"title":   fmt.Sprintf("Review PR #%s", rec.StringProp("number")),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  prompt,
			})
			if err != nil {
				return Result{}, err
			}
			if pRec, ok := spRes.Data.(domain.Record); ok {
				_, _ = d.store.Relate(ctx, pRec.Ref(), "reviews", rec.Ref(), nil)
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Launched %s review pane for %s", harness, rec.ID), Data: spRes.Data, UIEffect: "focus_agents"}, nil
		}
		turnRec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    "user",
			"status":  "queued",
			"harness": harness,
			"prompt":  prompt,
			"taskId":  rec.StringProp("taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, turnRec.Ref(), "reviews", rec.Ref(), nil)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Queued %s review for %s", harness, rec.ID), Data: turnRec}, nil

	case "pr.approve":
		ref := domain.Ref{Kind: "pr", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		ghNote := ""
		if os.Getenv("BRIGHT_NO_EXEC") != "1" && rec.StringProp("repo") != "" && rec.StringProp("number") != "" {
			if ghBin, err := exec.LookPath("gh"); err == nil {
				cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				if err := exec.CommandContext(cmdCtx, ghBin, "pr", "review", rec.StringProp("number"), "-R", rec.StringProp("repo"), "--approve").Run(); err == nil {
					ghNote = " (via gh)"
				}
			}
		}
		updated, err := d.setPropertyWithRules(ctx, ref, "status", "approved")
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Approved %s%s", updated.ID, ghNote), Data: updated}, nil

	case "pr.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		u := rec.StringProp("url")
		openExternalAsync(u)
		return Result{ActionID: actionID, Message: "Opened PR: " + u, Data: u}, nil

	case "slack.reply":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":    "replied",
			"unread":    false,
			"lastReply": strArg(args, "text"),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s (%s)", rec.ID, rec.StringProp("channel")), Data: rec}, nil

	case "slack.promote_task":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		msgRec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		taskRes, err := d.Execute(ctx, "task.create", map[string]any{
			"title":    fmt.Sprintf("[%s] %s", msgRec.StringProp("channel"), msgRec.Title()),
			"priority": "p1",
			"harness":  d.store.DefaultHarness(ctx),
		})
		if err != nil {
			return Result{}, err
		}
		taskRec := taskRes.Data.(domain.Record)
		_, _ = d.store.Relate(ctx, taskRec.Ref(), "promoted_from", msgRec.Ref(), nil)
		d.applyInheritedProjects(ctx, taskRec, nil, msgRec.Ref())
		_, _ = d.store.SetProperty(ctx, ref, "unread", false)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Promoted %s -> %s", msgRec.ID, taskRec.Ref()), Data: taskRec}, nil

	case "slack.resolve":
		rec, err := d.patchWithRules(ctx, domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}, map[string]any{
			"status": "resolved",
			"unread": false,
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Resolved %s", rec.ID), Data: rec}, nil

	case "video.play":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "video", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		openExternalAsync(rec.StringProp("path"))
		return Result{ActionID: actionID, Message: fmt.Sprintf("Playing %s (%s)", rec.StringProp("path"), rec.StringProp("duration")), Data: rec}, nil

	case "video.transcribe":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":     "transcribed",
			"transcript": "Queued transcription job via agent pipeline.",
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Transcribed %s", rec.ID), Data: rec}, nil

	case "video.extract_frames":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":        "clipped",
			"keyframesNote": "Deterministic keyframe extraction scheduled (1fps).",
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Extracted keyframes for %s", rec.ID), Data: rec}, nil

	case "link.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "link", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		u := rec.StringProp("url")
		openExternalAsync(u)
		return Result{ActionID: actionID, Message: "Opened URL: " + u, Data: u}, nil

	case "link.summarize":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		if d.mux != nil {
			prompt := domain.WrapSummaryPrompt(fmt.Sprintf("Summarize this link concisely: %s (%s)", rec.StringProp("url"), rec.Title()))
			_, _ = d.Execute(ctx, "pane.spawn", map[string]any{
				"harness": harness,
				"title":   "Summarize · " + rec.Title(),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  prompt,
			})
		}
		updated, err := d.store.Patch(ctx, ref, map[string]any{
			"status":  "summarized",
			"summary": fmt.Sprintf("Dispatched %s to summarize %s", harness, rec.StringProp("url")),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Summarized %s via %s", rec.ID, harness), Data: updated}, nil

	case "link.attach_task":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		taskID := strArg(args, "taskId")
		if taskID == "" {
			tasks, _ := d.store.List(ctx, domain.Query{Kind: "task", Limit: 1})
			if len(tasks) > 0 {
				taskID = tasks[0].ID
			}
		}
		if taskID == "" {
			return Result{}, errors.New("taskId is required")
		}
		_, _ = d.store.SetProperty(ctx, ref, "taskId", taskID)
		rel, err := d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "references", ref, nil)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached %s -> task:%s", ref.ID, taskID), Data: rel}, nil

	case "document.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "document", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		p := rec.StringProp("path")
		if p != "" {
			openExternalAsync(p)
		}
		return Result{ActionID: actionID, Message: "Opened doc: " + p, Data: rec}, nil

	case "snippet.copy":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "snippet", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		copyClipboardAsync(rec.StringProp("code"))
		return Result{ActionID: actionID, Message: "Copied snippet " + rec.Title(), Data: rec}, nil

	case "question.ask":
		resolveKindDir := func(rawKind, rawDir string) (string, string) {
			k := strings.ToLower(strings.TrimSpace(rawKind))
			d := strings.ToLower(strings.TrimSpace(rawDir))
			switch {
			case k == "my_question" || k == "qa" || k == "from_user":
				if d == "" {
					d = "from_user"
				}
				return "my_question", d
			case k == "for_me" || k == "from_agent":
				if d == "" {
					d = "from_agent"
				}
				return "for_me", d
			case d == "from_user":
				return "my_question", "from_user"
			default:
				return "for_me", "from_agent"
			}
		}
		qKind, dir := resolveKindDir(strArg(args, "questionKind"), strArg(args, "direction"))
		taskID := strArg(args, "taskId")
		paneID := strArg(args, "paneId")
		groupID := strArg(args, "groupId")
		groupTitle := strArg(args, "groupTitle")

		if batch, ok := args["questions"].([]any); ok && len(batch) > 0 {
			if groupID == "" {
				groupID = fmt.Sprintf("grp-%d", time.Now().UnixNano())
			}
			if groupTitle == "" {
				groupTitle = strArg(args, "title")
			}
			created := make([]domain.Record, 0, len(batch))
			for idx, raw := range batch {
				item, ok := raw.(map[string]any)
				if !ok {
					return Result{}, errors.New("each item in questions must be an object")
				}
				qTitle := strArg(item, "title")
				if qTitle == "" {
					qTitle = strArg(item, "question")
				}
				if qTitle == "" {
					return Result{}, errors.New("each question in batch requires title")
				}
				itemKind, itemDir := resolveKindDir(cmp.Or(strArg(item, "questionKind"), qKind), cmp.Or(strArg(item, "direction"), dir))
				qAns := strArg(item, "answer")
				qSt := "open"
				if qAns != "" {
					qSt = "answered"
				}
				props := map[string]any{
					"title":        qTitle,
					"details":      strArg(item, "details"),
					"questionKind": itemKind,
					"direction":    itemDir,
					"choices":      item["choices"],
					"recommended":  strArg(item, "recommended"),
					"groupId":      groupID,
					"groupTitle":   groupTitle,
					"groupOrder":   idx + 1,
					"status":       qSt,
					"answer":       qAns,
					"taskId":       taskID,
					"paneId":       paneID,
				}
				rec, err := d.store.Create(ctx, "question", "", props)
				if err != nil {
					return Result{}, err
				}
				if taskID != "" {
					_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "asks", rec.Ref(), nil)
				}
				if paneID != "" {
					_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", rec.Ref(), nil)
				}
				d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
				created = append(created, rec)
			}
			return Result{
				ActionID: actionID,
				Message:  fmt.Sprintf("Recorded %d grouped questions (%s)", len(created), groupID),
				Data:     map[string]any{"groupId": groupID, "questions": created},
			}, nil
		}

		title := strArg(args, "title")
		if title == "" {
			return Result{}, errors.New("title is required")
		}
		ans := strArg(args, "answer")
		st := "open"
		if ans != "" {
			st = "answered"
		}
		rec, err := d.store.Create(ctx, "question", "", map[string]any{
			"title":        title,
			"details":      strArg(args, "details"),
			"questionKind": qKind,
			"direction":    dir,
			"choices":      args["choices"],
			"recommended":  strArg(args, "recommended"),
			"groupId":      groupID,
			"groupTitle":   groupTitle,
			"status":       st,
			"answer":       ans,
			"taskId":       taskID,
			"paneId":       paneID,
		})
		if err != nil {
			return Result{}, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "asks", rec.Ref(), nil)
		}
		if paneID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", rec.Ref(), nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
		return Result{ActionID: actionID, Message: "Recorded question " + rec.ID, Data: rec}, nil

	case "question.answer":
		ref := domain.Ref{Kind: "question", ID: strArg(args, "id")}
		ans := strArg(args, "answer")
		if ans == "" {
			return Result{}, errors.New("answer is required")
		}
		rec, err := d.patchWithRules(ctx, ref, map[string]any{
			"answer": ans,
			"status": "answered",
		})
		if err != nil {
			return Result{}, err
		}
		// If the question came from a live agent pane, forward the answer right into its PTY!
		if pid := rec.StringProp("paneId"); pid != "" && d.mux != nil {
			if pInfo, ok := d.mux.Get(pid); ok && pInfo.Alive {
				_ = d.mux.SendLine(pid, ans, true)
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Answered %s", rec.ID), Data: rec}, nil

	case "question.answer_batch":
		type answerPair struct {
			id     string
			answer string
		}
		var pairs []answerPair
		switch raw := args["answers"].(type) {
		case []any:
			for _, item := range raw {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				id := strArg(m, "id")
				ans := strings.TrimSpace(strArg(m, "answer"))
				if id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans})
				}
			}
		case map[string]any:
			keys := make([]string, 0, len(raw))
			for k := range raw {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, id := range keys {
				ans := strings.TrimSpace(domain.FormatValue(raw[id]))
				if id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans})
				}
			}
		case map[string]string:
			keys := make([]string, 0, len(raw))
			for k := range raw {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, id := range keys {
				ans := strings.TrimSpace(raw[id])
				if id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans})
				}
			}
		}
		if len(pairs) == 0 {
			return Result{}, errors.New("answers is required")
		}
		updated := make([]domain.Record, 0, len(pairs))
		byPane := map[string][]domain.Record{}
		var paneOrder []string
		for _, p := range pairs {
			rec, err := d.store.Patch(ctx, domain.Ref{Kind: "question", ID: p.id}, map[string]any{
				"answer": p.answer,
				"status": "answered",
			})
			if err != nil {
				return Result{}, err
			}
			updated = append(updated, rec)
			if pid := rec.StringProp("paneId"); pid != "" {
				if _, seen := byPane[pid]; !seen {
					paneOrder = append(paneOrder, pid)
				}
				byPane[pid] = append(byPane[pid], rec)
			}
		}
		forwarded := 0
		if d.mux != nil {
			for _, pid := range paneOrder {
				pInfo, ok := d.mux.Get(pid)
				if !ok || !pInfo.Alive {
					continue
				}
				qs := byPane[pid]
				var msg string
				if len(qs) == 1 {
					msg = qs[0].StringProp("answer")
				} else {
					var b strings.Builder
					for i, q := range qs {
						if i > 0 {
							b.WriteByte('\n')
						}
						fmt.Fprintf(&b, "%d. %s -> %s", i+1, q.Title(), q.StringProp("answer"))
					}
					msg = b.String()
				}
				if err := d.mux.SendLine(pid, msg, true); err == nil {
					forwarded++
				}
			}
		}
		msg := fmt.Sprintf("Answered %d question(s)", len(updated))
		if forwarded > 0 {
			msg += fmt.Sprintf(" · sent to %d live pane(s)", forwarded)
		}
		return Result{ActionID: actionID, Message: msg, Data: updated}, nil

	case "question.dismiss":
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "question", ID: strArg(args, "id")}, "status", "dismissed")
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Dismissed " + rec.ID, Data: rec}, nil

	case "step.create", "pipeline.add_step":
		pipeID := strArg(args, "pipelineId")
		if actionID == "pipeline.add_step" && pipeID == "" {
			return Result{}, errors.New("pipelineId is required")
		}
		name := strArg(args, "name")
		if name == "" {
			return Result{}, errors.New("name is required")
		}
		stepKind := strArg(args, "stepKind")
		if stepKind == "" {
			stepKind = "agent"
		}
		rec, err := d.store.Create(ctx, "step", "", map[string]any{
			"name":     name,
			"title":    name,
			"expect":   strArg(args, "expect"),
			"action":   strArg(args, "action"),
			"stepKind": stepKind,
			"harness":  strArg(args, "harness"),
			"prompt":   strArg(args, "prompt"),
			"command":  strArg(args, "command"),
		})
		if err != nil {
			return Result{}, err
		}
		if pipeID != "" {
			order := intArg(args, "order")
			if order <= 0 {
				if pipeRec, perr := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}); perr == nil {
					existing, _ := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
					order = (len(existing) + 1) * 10
				} else {
					order = 10
				}
			}
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}, "has_step", rec.Ref(), map[string]any{"order": order})
			return Result{ActionID: actionID, Message: fmt.Sprintf("Added step %s to %s", rec.Title(), pipeID), Data: rec}, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created reusable step %s", rec.Title()), Data: rec}, nil

	case "pipeline.attach_step":
		pipeID := strArg(args, "pipelineId")
		stepID := strArg(args, "stepId")
		if pipeID == "" || stepID == "" {
			return Result{}, errors.New("pipelineId and stepId are required")
		}
		pipeRec, err := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
		if err != nil {
			return Result{}, err
		}
		stepRec, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: stepID})
		if err != nil {
			return Result{}, err
		}
		order := intArg(args, "order")
		if order <= 0 {
			existing, _ := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
			order = (len(existing) + 1) * 10
		}
		rel, err := d.store.Relate(ctx, pipeRec.Ref(), "has_step", stepRec.Ref(), map[string]any{"order": order})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached step %s to %s (order=%d)", stepRec.Title(), pipeRec.Title(), order), Data: rel}, nil

	case "pipeline.detach_step", "pipeline.remove_step":
		pipeID := strArg(args, "pipelineId")
		stepID := strArg(args, "stepId")
		if pipeID == "" || stepID == "" {
			return Result{}, errors.New("pipelineId and stepId are required")
		}
		if err := d.store.Unrelate(ctx, domain.Ref{Kind: "pipeline", ID: pipeID}, "has_step", domain.Ref{Kind: "step", ID: stepID}); err != nil {
			return Result{}, err
		}
		if actionID == "pipeline.remove_step" && boolArg(args, "delete", false) {
			if _, err := d.store.Archive(ctx, domain.Ref{Kind: "step", ID: stepID}); err != nil && !errors.Is(err, store.ErrNotFound) {
				return Result{}, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed & archived step %s from %s", stepID, pipeID)}, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Detached step %s from %s (step preserved)", stepID, pipeID)}, nil

	case "step.move", "pipeline.move_step":
		id := strArg(args, "id")
		if id == "" {
			id = strArg(args, "stepId")
		}
		dir := strArg(args, "direction")
		cur, err := d.store.Get(ctx, domain.Ref{Kind: "step", ID: id})
		if err != nil {
			return Result{}, err
		}
		pipeID := strArg(args, "pipelineId")
		if pipeID == "" {
			pipeID = cur.StringProp("pipelineId")
		}
		if pipeID == "" {
			// Infer from first incoming has_step relation.
			rels, _ := d.store.Related(ctx, cur.Ref(), "has_step")
			for _, r := range rels {
				if r.To == cur.Ref() && r.From.Kind == "pipeline" {
					pipeID = r.From.ID
					break
				}
			}
		}
		pipeRec, err := d.store.Get(ctx, domain.Ref{Kind: "pipeline", ID: pipeID})
		if err != nil {
			return Result{}, err
		}
		steps, err := pipeline.LoadStepRecords(ctx, d.store, pipeRec)
		if err != nil {
			return Result{}, err
		}
		idx := -1
		for i, s := range steps {
			if s.ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return Result{}, store.ErrNotFound
		}
		swapIdx := idx - 1
		if dir == "down" {
			swapIdx = idx + 1
		}
		if swapIdx >= 0 && swapIdx < len(steps) {
			steps[idx], steps[swapIdx] = steps[swapIdx], steps[idx]
			for i, s := range steps {
				_, _ = d.store.Relate(ctx, pipeRec.Ref(), "has_step", s.Ref(), map[string]any{"order": (i + 1) * 10})
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Moved step %s %s in %s", cur.Title(), dir, pipeRec.Title())}, nil

	case "schedule.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, errors.New("title is required")
		}
		every := intArg(args, "everySeconds")
		if every <= 0 {
			every = 300
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		rec, err := d.store.Create(ctx, "schedule", "", map[string]any{
			"title":        title,
			"enabled":      boolArg(args, "enabled", true),
			"everySeconds": every,
			"maxRuns":      intArg(args, "maxRuns"),
			"runCount":     0,
			"action":       strArg(args, "action"),
			"harness":      harness,
			"prompt":       strArg(args, "prompt"),
			"taskId":       strArg(args, "taskId"),
			"nextRunAt":    time.Now().UTC().Add(time.Duration(every) * time.Second).Format(time.RFC3339),
		})
		if err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: strArg(args, "taskId")})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created schedule %s (every %ds)", rec.Title(), every), Data: rec}, nil

	case "schedule.toggle":
		ref := domain.Ref{Kind: "schedule", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("enabled")
		patch := map[string]any{"enabled": next}
		if next && rec.StringProp("nextRunAt") == "" {
			every := rec.IntProp("everySeconds")
			if every <= 0 {
				every = 300
			}
			patch["nextRunAt"] = time.Now().UTC().Add(time.Duration(every) * time.Second).Format(time.RFC3339)
		}
		updated, err := d.store.Patch(ctx, ref, patch)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Schedule %s enabled=%v", rec.Title(), next), Data: updated}, nil

	case "schedule.run_now":
		ref := domain.Ref{Kind: "schedule", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		d.mu.RLock()
		sched := d.scheduler
		d.mu.RUnlock()
		if sched == nil {
			return Result{}, errors.New("scheduler not attached")
		}
		st, err := sched.FireSchedule(ctx, rec, time.Now().UTC())
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Triggered %s -> %s", rec.Title(), st)}, nil

	case "pomodoro.start":
		return d.updatePomodoro(ctx, strArg(args, "id"), "focus")
	case "pomodoro.pause":
		return d.updatePomodoro(ctx, strArg(args, "id"), "paused")
	case "pomodoro.stop":
		return d.updatePomodoro(ctx, strArg(args, "id"), "stopped")
	case "pomodoro.reset":
		return d.updatePomodoro(ctx, strArg(args, "id"), "reset")
	case "pomodoro.toggle":
		rec, err := d.resolvePomodoro(ctx, strArg(args, "id"))
		if err != nil {
			return Result{}, err
		}
		st := rec.StringProp("state")
		if st == "focus" || st == "break" {
			return d.updatePomodoro(ctx, rec.ID, "paused")
		}
		return d.updatePomodoro(ctx, rec.ID, "focus")

	case "pomodoro.pick":
		id := strArg(args, "id")
		if id == "" {
			id = "pomo-default"
		}
		state := strArg(args, "state")
		if state == "" {
			return Result{ActionID: actionID, Message: "Open Pomodoro picker", UIEffect: actionID, Meta: args}, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: id})
		if err != nil {
			return Result{}, err
		}
		patch := map[string]any{"state": state}
		switch state {
		case "focus":
			mins := rec.IntProp("focusMinutes")
			if mins <= 0 {
				mins = 25
			}
			if rec.IntProp("remainingSec") <= 0 || rec.StringProp("state") == "stopped" || rec.StringProp("state") == "break" {
				patch["remainingSec"] = mins * 60
			}
		case "break":
			mins := rec.IntProp("breakMinutes")
			if mins <= 0 {
				mins = 5
			}
			patch["remainingSec"] = mins * 60
		case "stopped":
			mins := rec.IntProp("focusMinutes")
			if mins <= 0 {
				mins = 25
			}
			patch["remainingSec"] = mins * 60
		}
		updated, err := d.store.Patch(ctx, rec.Ref(), patch)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pomodoro %s -> %s", updated.Title(), state), Data: updated}, nil

	case "pane.pick_layout":
		layout := strArg(args, "layout")
		if layout == "" {
			return Result{ActionID: actionID, Message: "Open layout picker", UIEffect: actionID, Meta: args}, nil
		}
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "mux.layout"}, "value", layout)
		return Result{ActionID: actionID, Message: "Mux layout -> " + layout, UIEffect: actionID, Meta: map[string]any{"layout": layout}}, nil

	case "pane.pick", "pipeline.pick":
		return Result{ActionID: actionID, Message: "Open picker: " + actionID, UIEffect: actionID, Meta: args}, nil

	case "tag.list", "tag.create", "tag.add", "tag.remove", "tag.set", "tag.records", "tag.run_action":
		return d.dispatchTagAction(ctx, actionID, args)

	case "view.use":
		return d.useView(ctx, actionID, args)

	case "project.list", "project.create", "project.assign", "project.items", "project.add_dir", "project.context", "project.add_context", "project.capture", "context.attach":
		return d.dispatchProjectAction(ctx, actionID, args)

	case "service.create", "service.list", "service.stop", "service.ask_stop", "service.open",
		"summary.refresh", "summary.toggle_read", "summary.mark_read", "summary.dont_care", "summary.care",
		"today.sweep":
		return d.dispatchSummaryAndServiceAction(ctx, actionID, args)

	case "today.open_page", "today.open_modal", "app.upgrade":
		return Result{ActionID: actionID, Message: "UI action: " + actionID, UIEffect: actionID, Meta: args}, nil

	case "catalog.list":
		all := d.catalog.All()
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d catalog action(s)", len(all)), Data: all}, nil

	case "app.version":
		info := buildinfo.Current()
		return Result{ActionID: actionID, Message: info.VersionLine(), Data: info}, nil

	case "app.about":
		info := buildinfo.Current()
		counts, _ := d.store.CountByKind(ctx)
		totalRecs := 0
		for _, n := range counts {
			totalRecs += n
		}
		harnesses := mux.SupportedHarnesses()
		about := map[string]any{
			"build":     info,
			"dbPath":    d.store.Path(),
			"nouns":     len(counts),
			"records":   totalRecs,
			"actions":   len(d.catalog.All()),
			"harnesses": harnesses,
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s · %d actions · %d records · db=%s", info.VersionLine(), len(d.catalog.All()), totalRecs, d.store.Path()),
			Data:     about,
		}, nil
	case "app.send":
		keys, err := ParseAppSendArgs(args)
		if err != nil {
			return Result{}, err
		}
		type appKeySender interface {
			SendAppKeys(keys []keymap.Key) (int, error)
		}
		sender, ok := d.mux.(appKeySender)
		if !ok || sender == nil {
			return Result{}, errors.New("no running bright daemon/TUI connected (launch `bright` first)")
		}
		delivered, err := sender.SendAppKeys(keys)
		if err != nil {
			return Result{}, err
		}
		names := make([]string, len(keys))
		for i, k := range keys {
			names[i] = k.Name
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Sent %d key(s) to %d TUI client(s): %s", len(keys), delivered, strings.Join(names, " ")),
			Data: map[string]any{
				"delivered": delivered,
				"count":     len(keys),
				"keys":      names,
			},
		}, nil
	}

	return Result{}, fmt.Errorf("no handler registered for action %q", actionID)
}

// ParseAppSendArgs decodes the `keys` and `text` arguments for `app.send` into
// ordered keymap.Key events.
func ParseAppSendArgs(args map[string]any) ([]keymap.Key, error) {
	var tokens []string
	switch v := args["keys"].(type) {
	case []string:
		tokens = append(tokens, v...)
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				tokens = append(tokens, s)
			} else if item != nil {
				tokens = append(tokens, domain.FormatValue(item))
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			var arr []string
			if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
				tokens = append(tokens, arr...)
				break
			}
		}
		if v != "" {
			tokens = append(tokens, v)
		}
	}
	var text string
	if raw, ok := args["text"]; ok && raw != nil {
		if s, ok := raw.(string); ok {
			text = s
		} else {
			text = domain.FormatValue(raw)
		}
	}
	return keymap.ParseKeySequence(tokens, text)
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

func (d *Dispatcher) resolvePomodoro(ctx context.Context, id string) (domain.Record, error) {
	if id != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: id}); err == nil {
			return rec, nil
		}
	}
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-default"}); err == nil {
		return rec, nil
	}
	list, err := d.store.List(ctx, domain.Query{Kind: "pomodoro", Limit: 1})
	if err == nil && len(list) > 0 {
		return list[0], nil
	}
	return domain.Record{}, errors.New("no pomodoro timer configured")
}

func (d *Dispatcher) updatePomodoro(ctx context.Context, id, target string) (Result, error) {
	rec, err := d.resolvePomodoro(ctx, id)
	if err != nil {
		return Result{}, err
	}
	ref := rec.Ref()
	mins := rec.IntProp("focusMinutes")
	if mins <= 0 {
		mins = 25
	}
	patch := map[string]any{}
	switch target {
	case "focus":
		patch["state"] = "focus"
		if rec.IntProp("remainingSec") <= 0 || rec.StringProp("state") == "stopped" {
			patch["remainingSec"] = mins * 60
		}
	case "paused":
		patch["state"] = "paused"
	case "stopped":
		patch["state"] = "stopped"
		patch["remainingSec"] = mins * 60
	case "reset":
		patch["state"] = "stopped"
		patch["remainingSec"] = mins * 60
	}
	updated, err := d.store.Patch(ctx, ref, patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: "pomodoro." + target, Message: fmt.Sprintf("Pomodoro %s -> %s", updated.Title(), updated.StringProp("state")), Data: updated}, nil
}

func openExternalAsync(target string) {
	if target == "" || os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return
	}
	go func() {
		if strings.HasSuffix(strings.ToLower(target), ".md") {
			if mtmBin, err := exec.LookPath("mtm"); err == nil {
				if err := exec.Command(mtmBin, "web", "open", target).Run(); err == nil {
					return
				}
			}
		}
		opener := "open"
		if runtime.GOOS == "linux" {
			opener = "xdg-open"
		}
		_ = exec.Command(opener, target).Run()
	}()
}

// CopyClipboard writes text asynchronously to the OS clipboard (macOS pbcopy,
// or Linux wl-copy/xclip/xsel), skipping execution when BRIGHT_NO_EXEC=1.
func CopyClipboard(text string) {
	copyClipboardAsync(text)
}

func copyClipboardAsync(text string) {
	if text == "" || os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return
	}
	go func() {
		candidates := [][]string{
			{"pbcopy"},
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
		for _, argv := range candidates {
			if _, err := exec.LookPath(argv[0]); err != nil {
				continue
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Stdin = strings.NewReader(text)
			if cmd.Run() == nil {
				return
			}
		}
	}()
}

// ReadClipboard reads plain text from the OS clipboard (macOS pbpaste), returning
// empty string when unavailable or when BRIGHT_NO_EXEC=1 in headless tests.
func ReadClipboard() string {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pbpaste").Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// RecordCopyText returns the primary copyable text representation for any record.
func RecordCopyText(rec domain.Record) string {
	switch rec.Kind {
	case "task":
		return cmp.Or(rec.TaskBody(), rec.Title())
	case "command":
		return cmp.Or(rec.StringProp("command"), rec.Title())
	case "snippet":
		return cmp.Or(rec.StringProp("code"), rec.Title())
	case "link", "pr":
		return cmp.Or(rec.StringProp("url"), rec.Title())
	case "document", "video":
		return cmp.Or(rec.StringProp("path"), rec.StringProp("body"), rec.Title())
	case "question":
		return cmp.Or(rec.StringProp("answer"), rec.StringProp("details"), rec.Title())
	case "turn":
		return cmp.Or(rec.StringProp("response"), rec.StringProp("prompt"), rec.Title())
	default:
		return cmp.Or(rec.StringProp("body"), rec.StringProp("value"), rec.Title())
	}
}

func parseBlocksArg(raw any) any {
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return []any{}
		}
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err == nil {
			return parsed
		}
	}
	return raw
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

// ValidateUIInput checks the catalog vocabulary for both interactive and headless calls.
func (d *Dispatcher) ValidateUIInput(id string, args map[string]any) error {
	spec, _ := d.catalog.Get(id)
	for _, param := range spec.Params {
		if len(param.Enum) > 0 {
			value, _ := args[param.Name].(string)
			if !slices.Contains(param.Enum, value) {
				return fmt.Errorf("invalid %s %s %q", spec.Verb, param.Name, value)
			}
		}
	}
	return nil
}

func (d *Dispatcher) handleUIHeadless(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "ui.motion", "ui.readline":
		if err := d.ValidateUIInput(actionID, args); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: actionID + " validated (no active UI)", Data: args}, nil
	case "ui.theme.pick":
		theme := strArg(args, "theme")
		if theme == "" {
			return Result{ActionID: actionID, Message: "Open theme picker", UIEffect: actionID, Meta: args}, nil
		}
		_, err := d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", theme)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Theme -> " + theme, Data: theme}, nil

	case "ui.theme.cycle":
		themes, _ := d.store.List(ctx, domain.Query{Kind: "theme", SortBy: "id"})
		curRec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"})
		cur := curRec.StringProp("value")
		if len(themes) == 0 {
			return Result{ActionID: actionID, Message: "No themes available"}, nil
		}
		next := themes[0].ID
		for i, th := range themes {
			if th.ID == cur {
				next = themes[(i+1)%len(themes)].ID
				break
			}
		}
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", next)
		return Result{ActionID: actionID, Message: "Theme -> " + next, Data: next}, nil

	case "ui.minor_mode.toggle":
		modeID := strArg(args, "mode")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "mode", ID: modeID})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("enabled")
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "enabled", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Minor mode %s enabled=%v", modeID, next), Data: updated}, nil

	case "ui.sandbox.open":
		return Result{
			ActionID: actionID,
			Message:  "Open Binding Sandbox",
			UIEffect: actionID,
			Meta:     args,
		}, nil

	default:
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("UI effect %s queued", actionID),
			UIEffect: actionID,
			Meta:     args,
		}, nil
	}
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
		harness := cmp.Or(strArg(args, "harness"), task.StringProp("harness"), d.store.DefaultHarness(ctx))
		res, err := d.Execute(ctx, "pane.spawn", map[string]any{
			"harness": harness, "title": fmt.Sprintf("%s · %s", task.Title(), harness),
			"cwd": task.StringProp("cwd"), "taskId": id, "prompt": text,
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
			if err := d.mux.SendLine(paneID, text, true); err != nil {
				return Result{}, err
			}
		} else if err != nil {
			return Result{}, fmt.Errorf("pane %q not found: %w", paneID, err)
		}
		turn, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role": "user", "status": "working", "prompt": text, "unread": false,
			"harness": cmp.Or(harness, task.StringProp("harness"), d.store.DefaultHarness(ctx)),
			"paneId":  paneID, "taskId": id,
		})
		if err != nil {
			return Result{}, err
		}
		if _, err := d.store.Relate(ctx, turn.Ref(), "about", task.Ref(), nil); err != nil {
			return Result{}, err
		}
		d.applyInheritedProjects(ctx, turn, nil, task.Ref(), domain.Ref{Kind: "pane", ID: paneID})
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
	return Result{ActionID: "task.send_prompt", Message: message, Data: data}, nil
}
