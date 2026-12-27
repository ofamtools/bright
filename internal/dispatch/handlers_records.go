package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

func (d *Dispatcher) dispatchRecordAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "record.list":
		recs, err := d.store.List(ctx, domain.Query{
			Kind:            strArg(args, "kind"),
			Search:          strArg(args, "search"),
			Tag:             strArg(args, "tag"),
			Limit:           intArg(args, "limit"),
			IncludeArchived: boolArg(args, "includeArchived", false),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d record(s)", len(recs)), Data: recs}, true, nil

	case "record.show":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		rels, _ := d.store.Related(ctx, ref, "")
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s · %s", rec.Ref(), rec.Title()),
			Data:     map[string]any{"record": rec, "relations": rels},
		}, true, nil

	case "record.create":
		kind := strArg(args, "kind")
		if kind == "" {
			return Result{}, true, errors.New("kind is required")
		}
		props := maps.Clone(jsonMapArg(args, "props"))
		if props == nil {
			props = map[string]any{}
		}
		if err := d.resolveProperties(ctx, kind, props, false); err != nil {
			return Result{}, true, err
		}
		if title := strArg(args, "title"); title != "" {
			props["title"] = title
		}
		explicitProjs := parseStringListArg(args["projects"])
		if pid := strings.TrimSpace(strArg(args, "projectId")); pid != "" {
			explicitProjs = append(explicitProjs, pid)
		}
		rec, known, err := d.createRecord(ctx, domain.FiledAs(kind, strArg(args, "id"), props), strArg(args, "id"), props)
		if err != nil {
			return Result{}, true, err
		}
		if known {
			res, err := d.reuseFolder(ctx, rec, append(explicitProjs, domain.FormatValue(props["projectId"])))
			return res, true, err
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
			switch rec.Kind {
			case "document", "page", "link", "pr", "context", "decision", "question", "service", "summary_report", "checklist":
				d.relatePaneArtifact(ctx, paneID, rec.Ref())
			}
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
		for _, pid := range d.applyInheritedProjects(ctx, rec, explicitProjs, parentRefs...) {
			if rec.Kind == "dir" { // the project lists its folders too
				d.onAttachedToProject(ctx, rec.Ref(), domain.Ref{Kind: "project", ID: pid})
			}
		}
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
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created %s", rec.Ref()), Done: rec, Warnings: warnings}, true, nil

	case "record.set":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		key := strArg(args, "key")
		if ref.IsZero() || key == "" {
			return Result{}, true, errors.New("kind, id, and key are required")
		}
		value := args["value"]
		if value == nil {
			value = ""
		}
		props := map[string]any{key: value}
		if err := d.resolveProperties(ctx, ref.Kind, props, true); err != nil {
			return Result{}, true, err
		}
		rec, err := d.setPropertyWithRules(ctx, ref, key, props[key])
		if err != nil {
			return Result{}, true, err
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
		case "setting":
			warnings = d.blockedChoice(ctx, rec)
		}
		if ref.Kind == "task" && key == "status" && strings.EqualFold(domain.FormatValue(props[key]), "done") && d.taskCascadeDoneEnabled(ctx) {
			if n := d.cascadeTaskDone(ctx, ref.ID); n > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Set %s.status=done (+%d subtask(s))", rec.Ref(), n), Done: rec}, true, nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Set %s.%s", rec.Ref(), key), Done: rec, Warnings: warnings}, true, nil

	case "record.toggle_star", "record.toggle_pin":
		prop := "starred"
		if actionID == "record.toggle_pin" {
			prop = "pinned"
		}
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		if ref.IsZero() {
			return Result{}, true, errors.New("kind and id are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		next := !rec.BoolProp(prop)
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), prop, next)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s=%v", rec.Ref(), prop, next), Done: updated}, true, nil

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
					return Result{}, true, err
				}
			}
			if closedLive {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & permanently deleted %s", ref), Done: ref}, true, nil
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Permanently deleted %s (u to undo)", ref), Done: ref}, true, nil
		}
		if ref.Kind == "pane" {
			rec, err := d.store.Patch(ctx, ref, map[string]any{
				"archived":   true,
				"archivedAt": time.Now().UTC().Format(time.RFC3339),
				"runStatus":  "archived",
			})
			if err != nil {
				if closedLive && errors.Is(err, store.ErrNotFound) {
					return Result{ActionID: actionID, Message: fmt.Sprintf("Archived & closed %s", ref), Done: ref}, true, nil
				}
				return Result{}, true, err
			}
			if closedLive {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Archived & closed %s (u to undo)", ref), Done: rec}, true, nil
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Archived %s (u to undo)", ref), Done: rec}, true, nil
		}
		if ref.Kind == "lane" {
			allLanes, _ := d.store.List(ctx, domain.Query{Kind: "lane", Limit: 5000})
			activeLanes := make([]domain.Record, 0, len(allLanes))
			for _, l := range allLanes {
				if !l.BoolProp("archived") {
					activeLanes = append(activeLanes, l)
				}
			}
			postOrder := domain.BuildLaneForest(activeLanes).PostOrder(ref.ID)
			if len(postOrder) > 1 {
				refs := make([]domain.Ref, len(postOrder))
				for i, l := range postOrder {
					refs[i] = l.Ref()
				}
				archived, err := d.store.ArchiveBatch(ctx, refs)
				if err != nil {
					return Result{}, true, err
				}
				if len(archived) > 0 {
					rootRec := archived[len(archived)-1]
					return Result{
						ActionID: actionID,
						Message:  fmt.Sprintf("Archived %s + %d sublane(s) bottom-up (u to undo all %d)", ref, len(archived)-1, len(archived)),
						Done:     rootRec,
					}, true, nil
				}
			}
		}
		if ref.Kind == "task" && d.taskCascadeArchiveEnabled(ctx) {
			postOrder := d.collectTaskArchivePostOrder(ctx, ref.ID)
			if len(postOrder) > 1 {
				refs := make([]domain.Ref, len(postOrder))
				for i, t := range postOrder {
					refs[i] = t.Ref()
				}
				archived, err := d.store.ArchiveBatch(ctx, refs)
				if err != nil {
					return Result{}, true, err
				}
				if len(archived) > 0 {
					rootRec := archived[len(archived)-1]
					return Result{
						ActionID: actionID,
						Message:  fmt.Sprintf("Archived %s + %d subtask(s) bottom-up (u to undo all %d)", ref, len(archived)-1, len(archived)),
						Done:     rootRec,
					}, true, nil
				}
			}
		}
		rec, err := d.store.Archive(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Archived %s (u to undo)", ref), Done: rec}, true, nil

	case "record.restore":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Unarchive(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Restored %s", ref), Done: rec}, true, nil

	case "record.duplicate":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		orig, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		cpProps := orig.Clone().Props
		if title := orig.StringProp("title"); title != "" {
			cpProps["title"] = title + " (copy)"
		}
		dup, err := d.store.Create(ctx, orig.Kind, "", cpProps)
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, dup, nil, orig.Ref())
		return Result{ActionID: actionID, Message: fmt.Sprintf("Duplicated -> %s", dup.Ref()), Done: dup}, true, nil

	case "record.rename":
		oldKind := strArg(args, "kind")
		oldID := strArg(args, "id")
		newID := strArg(args, "newId")
		newKind := strArg(args, "newKind")
		if newKind == "" {
			newKind = oldKind
		}
		if oldKind == "" || oldID == "" || newID == "" {
			return Result{}, true, errors.New("kind, id, and newId are required")
		}
		res, err := d.store.Relink(ctx, domain.Ref{Kind: oldKind, ID: oldID}, domain.Ref{Kind: newKind, ID: newID})
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Renamed %s -> %s (%d relation(s), %d record(s) updated)", res.OldRef, res.NewRef, res.RelationsUpdated, res.RecordsUpdated),
			Done:     res,
		}, true, nil

	case "record.copy":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		copied := RecordCopyText(rec)
		reg := strArg(args, "register")
		if d.registers != nil {
			cloned := rec.Clone()
			rk := domain.RegisterRecord
			tok := ""
			if rec.Kind == "attachment" {
				rk = domain.RegisterAttachment
				if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
					tok = "@" + p
				}
			} else if rec.Kind == "file" || rec.Kind == "dir" {
				rk = domain.RegisterFile
				if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
					tok = "@" + p
				}
			}
			d.storeRegister(ctx, reg, domain.RegisterEntry{
				Kind:   rk,
				Text:   copied,
				Token:  tok,
				Label:  rec.Title(),
				Record: &cloned,
			})
		}
		if reg != domain.RegBlackHole {
			copyClipboardAsync(copied)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Copied %s: %s", rec.Kind, rec.Title()), Done: rec}, true, nil

	case "record.paste":
		kind := strings.TrimSpace(strArg(args, "kind"))
		id := strings.TrimSpace(strArg(args, "id"))
		afterID := strings.TrimSpace(strArg(args, "afterId"))
		text := strings.TrimSpace(strArg(args, "text"))
		intoID := strings.TrimSpace(strArg(args, "parentId"))

		var cpProps map[string]any
		if kind != "" && id != "" {
			orig, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
			if err != nil {
				return Result{}, true, err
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
			return Result{}, true, errors.New("nothing to paste (provide kind+id or text)")
		}

		if kind == "task" && cmp.Or(intoID, afterID) != "" {
			if anchor, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: cmp.Or(intoID, afterID)}); err == nil {
				parentID := anchor.StringProp("parentId")
				level := max(1, anchor.IntProp("level"))
				order := anchor.IntProp("order") + 1
				if intoID != "" {
					parentID, level, order = anchor.ID, level+1, 1
				}
				if siblings, lerr := d.store.List(ctx, domain.Query{Kind: "task", Limit: 2000}); lerr == nil {
					for _, sib := range siblings {
						if sib.StringProp("parentId") == parentID && (intoID != "" || sib.IntProp("order") >= order) {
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
			return Result{}, true, err
		}
		var pasteParents []domain.Ref
		if kind != "" && id != "" {
			pasteParents = append(pasteParents, domain.Ref{Kind: kind, ID: id})
		}
		if near := cmp.Or(intoID, afterID); near != "" {
			pasteParents = append(pasteParents, domain.Ref{Kind: "task", ID: near})
		}
		d.applyInheritedProjects(ctx, pasted, parseStringListArg(args["projectId"]), pasteParents...)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pasted %s: %s", pasted.Kind, pasted.Title()), Done: pasted}, true, nil

	case "record.undo":
		msg, err := d.store.Undo(ctx)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "relation.add":
		from := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}
		to := domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		rel, err := d.store.Relate(ctx, from, strArg(args, "edge"), to, nil)
		if err != nil {
			return Result{}, true, err
		}
		d.syncLanePaneRelation(ctx, from, to, rel.Edge)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Related %s -[%s]-> %s", from, rel.Edge, to), Done: rel}, true, nil

	case "relation.remove":
		from := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}
		to := domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		edge := strArg(args, "edge")
		if err := d.store.Unrelate(ctx, from, edge, to); err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Unrelated %s -[%s]-> %s", from, edge, to)}, true, nil

	case "record.graph":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		depth := intArg(args, "depth")
		if depth <= 0 {
			depth = 2
		}
		g, err := d.store.ConnectedGraph(ctx, ref, depth)
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s: %d direct, %d indirect connected record(s)", ref, len(g.Direct), len(g.Indirect)),
			Data:     g,
		}, true, nil

	case "relation.list":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rels, err := d.store.Related(ctx, ref, strArg(args, "edge"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d relation(s)", len(rels)), Data: rels}, true, nil

	case "noun.define":
		kind := strings.ToLower(strArg(args, "kind"))
		if kind == "" {
			return Result{}, true, errors.New("kind is required")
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
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Defined noun %q (zero migrations)", kind), Done: rec}, true, nil

	case "noun.list":
		schemas, err := d.store.NounSchemas(ctx)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d noun(s)", len(schemas)), Data: schemas}, true, nil

	case "noun.missing_action":
		kind := strings.TrimSpace(strArg(args, "kind"))
		title := strings.TrimSpace(strArg(args, "title"))
		details := strings.TrimSpace(strArg(args, "details"))
		rec, err := d.store.AddMissingAction(ctx, kind, title, details)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Added missing action for %s: %s", kind, rec.Title()), Done: rec}, true, nil

	case "noun.sync_tailors":
		n, err := d.store.SyncAllNounTailors(ctx, true, strings.TrimSpace(strArg(args, "projectId")))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Synced tailor tasks and lanes for %d noun(s)", n), Done: map[string]any{"count": n}}, true, nil
	}
	return Result{}, false, nil
}
