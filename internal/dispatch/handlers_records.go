package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/review"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/store/projectnorm"
	"ofam.dev/o-hostkit/dedup"
)

// linkCapture gives rec the pane and the projects of a capture: rec itself, or one with the same
// content as rec. The projects come first, as the one that rec names would hide those of the parents.
// With noProject it gets the pane only.
func (d *Dispatcher) linkCapture(ctx context.Context, rec, capture domain.Record, explicit []string, noProject bool) []string {
	if domain.AutoPaneRecord(rec.Kind, d.nounSchema(ctx, rec.Kind)) {
		d.relatePaneArtifact(ctx, capture.StringProp("paneId"), rec.Ref())
	}
	if noProject {
		return nil
	}
	var parents []domain.Ref
	for _, spec := range captureParents(capture.Kind) {
		if id := strings.TrimSpace(capture.StringProp(spec[0])); id != "" {
			parents = append(parents, domain.Ref{Kind: spec[1], ID: id})
		}
	}
	explicit = append([]string{capture.StringProp("projectId")}, explicit...)
	return d.applyInheritedProjects(ctx, rec, d.resolveInheritedProjects(ctx, explicit, parents...))
}

// captureParents are the properties that name a record from which a new one has its projects, each
// with the noun of that record.
func captureParents(kind string) [][2]string {
	return [][2]string{
		{"taskId", "task"}, {"parentId", kind}, {"paneId", "pane"}, {"orchestratorPaneId", "pane"},
		{"laneId", "lane"}, {"runId", "run"}, {"worktreeId", "worktree"}, {"repoId", "repo"},
	}
}

func (d *Dispatcher) dispatchRecordAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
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
		noProject := boolArg(args, withoutProject, false)
		if noProject {
			explicitProjs = nil
			delete(props, "projectId")
		}
		filedKind := domain.FiledAs(kind, strArg(args, "id"), props)
		d.rewriteMarkdownProps(ctx, filedKind, props)
		if filedKind == "lane" && strings.TrimSpace(domain.FormatValue(props["orchestratorPaneId"])) == "" {
			if pid := d.callerPaneID(ctx, nil); pid != "" {
				props["orchestratorPaneId"] = pid
			}
		}
		if dedup.IsReviewableKind(filedKind) {
			chk := review.CheckCapture(ctx, d.store, filedKind, props, explicitProjs)
			if chk.Ignored {
				return Result{ActionID: actionID, Message: "Dropped by ignore rule: " + chk.MatchedRule.Title}, true, nil
			}
			if chk.Duplicate && chk.Existing.ID != "" && strings.TrimSpace(strArg(args, "id")) == "" {
				d.linkCapture(ctx, chk.Existing, domain.Record{Kind: kind, Props: props}, explicitProjs, noProject)
				return Result{ActionID: actionID, Message: fmt.Sprintf("Reused %s (content-hash dedup)", chk.Existing.Ref()), Done: chk.Existing}, true, nil
			}
			review.StampCapture(filedKind, props, chk.ContentHash)
		}
		rec, known, err := d.createRecord(ctx, filedKind, strArg(args, "id"), props)
		if err != nil {
			return Result{}, true, err
		}
		if known {
			res, err := d.reuseFolder(ctx, rec, append(explicitProjs, domain.FormatValue(props["projectId"])))
			return res, true, err
		}
		for _, pid := range d.linkCapture(ctx, rec, domain.Record{Kind: kind, Props: rec.Props}, explicitProjs, noProject) {
			if rec.Kind == "dir" {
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
		if d.isMarkdownWriteProp(ctx, ref.Kind, key) {
			if s, ok := props[key].(string); ok {
				props[key] = d.rewriteMarkdownLinks(ctx, s)
			}
		}
		var (
			rec domain.Record
			err error
		)
		if ref.Kind == "task" && key == "title" {
			if patch, ok := d.taskTitlePreservePatch(ctx, ref, domain.FormatValue(props[key])); ok {
				rec, err = d.patchWithRules(ctx, ref, patch)
			} else {
				rec, err = d.setPropertyWithRules(ctx, ref, key, props[key])
			}
		} else {
			rec, err = d.setPropertyWithRules(ctx, ref, key, props[key])
		}
		if err != nil {
			return Result{}, true, err
		}
		if key == "projectId" && projectnorm.IsSingleProjectKind(ref.Kind) {
			if synced, serr := projectnorm.SyncSingleProject(ctx, d.store, rec, rec.StringProp("projectId")); serr == nil {
				rec = synced
			}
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

	case "record.delete":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		permanent := boolArg(args, "permanent", false)
		closedLive := ref.Kind == "pane" && d.mux != nil && d.mux.Close(ref.ID) == nil
		if permanent {
			if err := d.store.Delete(ctx, ref); err != nil && !(closedLive && errors.Is(err, store.ErrNotFound)) {
				return Result{}, true, err
			}
			if closedLive {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & permanently deleted %s", ref), Done: ref}, true, nil
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Permanently deleted %s (u to undo)", ref), Done: ref}, true, nil
		}
		if ref.Kind == "pane" {
			rec, err := d.store.Patch(ctx, ref, map[string]any{
				"archived": true, "archivedAt": time.Now().UTC().Format(time.RFC3339), "runStatus": "archived",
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
			var active []domain.Record
			for _, l := range allLanes {
				if !l.BoolProp("archived") {
					active = append(active, l)
				}
			}
			if res, ok, err := d.archiveSubtreeBatch(ctx, actionID, ref, "sublane", domain.BuildLaneForest(active).PostOrder(ref.ID)); ok || err != nil {
				return res, true, err
			}
		}
		if ref.Kind == "task" && d.taskCascadeArchiveEnabled(ctx) {
			if res, ok, err := d.archiveSubtreeBatch(ctx, actionID, ref, "subtask", d.collectTaskArchivePostOrder(ctx, ref.ID)); ok || err != nil {
				return res, true, err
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
		oldKind, oldID, newID := strArg(args, "kind"), strArg(args, "id"), strArg(args, "newId")
		newKind := cmp.Or(strArg(args, "newKind"), oldKind)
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
		copied := RecordCopyText(rec, d.schemaFor(ctx, rec.Kind))
		reg := strArg(args, "register")
		if d.registers != nil {
			cloned := rec.Clone()
			rk, tok := domain.RegisterRecord, ""
			if rec.Kind == "attachment" {
				rk = domain.RegisterAttachment
			} else if rec.Kind == "file" || rec.Kind == "dir" {
				rk = domain.RegisterFile
			}
			if rk != domain.RegisterRecord {
				if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
					tok = "@" + p
				}
			}
			d.storeRegister(ctx, reg, domain.RegisterEntry{Kind: rk, Text: copied, Token: tok, Label: rec.Title(), Record: &cloned})
		}
		if reg != domain.RegBlackHole {
			copyClipboardAsync(copied)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Copied %s: %s", rec.Kind, rec.Title()), Done: rec}, true, nil

	case "record.copy_title", "record.copy_id", "record.copy_ref", "record.copy_markdown", "record.copy_prop":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		reg := strArg(args, "register")
		var label, text string
		switch actionID {
		case "record.copy_title":
			label, text = "title", rec.Title()
		case "record.copy_id":
			label, text = "ID", rec.ID
		case "record.copy_ref":
			label, text = "ref", rec.Ref().String()
		case "record.copy_markdown":
			label, text = "Markdown link", RecordMarkdownLink(rec, d.schemaFor(ctx, rec.Kind), d.activeWebURL())
		case "record.copy_prop":
			prop := strings.TrimSpace(strArg(args, "prop"))
			if prop == "" {
				return Result{ActionID: actionID, Message: "Open property yank picker", UIEffect: actionID, Meta: args}, true, nil
			}
			val, ok := rec.Prop(prop)
			if !ok {
				return Result{}, true, fmt.Errorf("%s has no property %q", rec.Ref(), prop)
			}
			text = strings.TrimSpace(domain.FormatValue(val))
			if text == "" {
				return Result{}, true, fmt.Errorf("%s property %q is empty", rec.Ref(), prop)
			}
			label = prop
		}
		if strings.TrimSpace(text) == "" {
			return Result{}, true, fmt.Errorf("%s has empty %s", rec.Ref(), label)
		}
		d.yankText(ctx, reg, label, text, rec)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Copied %s: %s", label, text), Done: text}, true, nil

	case "record.paste":
		kind, id := strings.TrimSpace(strArg(args, "kind")), strings.TrimSpace(strArg(args, "id"))
		afterID, text, intoID := strings.TrimSpace(strArg(args, "afterId")), strings.TrimSpace(strArg(args, "text")), strings.TrimSpace(strArg(args, "parentId"))
		var cpProps map[string]any
		if kind != "" && id != "" {
			orig, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
			if err != nil {
				return Result{}, true, err
			}
			cpProps = orig.Clone().Props
		} else if text != "" {
			kind = cmp.Or(kind, "task")
			cpProps = map[string]any{"title": text}
			if kind == "task" {
				cpProps["body"], cpProps["status"] = text, "todo"
			}
		} else {
			return Result{}, true, errors.New("nothing to paste (provide kind+id or text)")
		}
		delete(cpProps, "order")
		var pasteAnchorID, pasteParentID, pasteListID string
		var pasteFirst bool
		if kind == "task" && cmp.Or(intoID, afterID) != "" {
			if anchor, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: cmp.Or(intoID, afterID)}); err == nil {
				parentID, level := anchor.StringProp("parentId"), max(1, anchor.IntProp("level"))
				if intoID != "" {
					parentID, level = anchor.ID, level+1
					pasteFirst = true
				} else {
					pasteAnchorID = anchor.ID
				}
				pasteParentID = parentID
				pasteListID = domain.TaskChecklistID(anchor)
				cpProps["parentId"], cpProps["level"] = parentID, level
				if cid := strings.TrimSpace(anchor.StringProp("checklistId")); cid != "" {
					cpProps["checklistId"] = cid
				}
			}
		}
		pasted, err := d.store.Create(ctx, kind, "", cpProps)
		if err != nil {
			return Result{}, true, err
		}
		if kind == "task" && pasteListID != "" {
			if all, byID, lerr := d.loadActiveTasks(ctx); lerr == nil {
				sibs := orderedTaskChildren(all, byID, pasteParentID, pasteListID, d.store.TaskOrderRanks(ctx))
				var reordered []domain.Record
				if pasteFirst {
					reordered = append([]domain.Record{pasted}, slices.DeleteFunc(slices.Clone(sibs), func(r domain.Record) bool { return r.ID == pasted.ID })...)
				} else if pasteAnchorID != "" {
					reordered = insertSiblingRelative(sibs, pasted, pasteAnchorID, false)
				}
				if len(reordered) > 0 {
					_ = d.saveTaskSiblingOrder(ctx, pasteListID, pasteParentID, reordered)
				}
			}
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

	case "undo.prune", "undo.clear":
		// Only the explicit clear action may pass zero to the store.
		keep := 0
		if actionID == "undo.prune" {
			if raw, supplied := args["keep"]; supplied {
				n, err := strconv.Atoi(strings.TrimSpace(domain.FormatValue(raw)))
				if err != nil || n <= 0 {
					return Result{}, true, errors.New("keep must be a positive integer")
				}
				keep = n
			} else {
				keep = d.store.UndoMaxNodes(ctx)
				if keep <= 0 {
					return Result{ActionID: actionID, Message: "Undo history is unlimited. Specify a positive count to prune.", Done: int64(0)}, true, nil
				}
			}
		}
		removed, err := d.store.PruneUndoTree(ctx, keep)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Undo steps removed: %d", removed), Done: removed}, true, nil

	case "record.undo":
		msg, err := d.store.Undo(ctx)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "record.undo_other":
		msg, err := d.store.UndoOther(ctx, strArg(args, "origin"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "record.redo":
		msg, err := d.store.Redo(ctx)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "record.undo_goto":
		msg, err := d.store.UndoGoto(ctx, strArg(args, "nodeId"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "record.undo_node":
		msg, err := d.store.UndoRevertNode(ctx, strArg(args, "nodeId"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "record.redo_node":
		msg, err := d.store.UndoApplyNode(ctx, strArg(args, "nodeId"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: msg}, true, nil

	case "record.undo_tree":
		tree, err := d.store.UndoTree(ctx, cmp.Or(max(0, intArg(args, "limit")), 200))
		if err != nil {
			return Result{}, true, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d node(s), %d branch(es), %d fork(s), depth %d", len(tree.Nodes), tree.BranchCount, tree.ForkCount, tree.Depth),
			Data:     tree,
		}, true, nil

	case "relation.add":
		from, to := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}, domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		rel, err := d.store.Relate(ctx, from, strArg(args, "edge"), to, nil)
		if err != nil {
			return Result{}, true, err
		}
		d.syncLanePaneRelation(ctx, from, to, rel.Edge)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Related %s -[%s]-> %s", from, rel.Edge, to), Done: rel}, true, nil

	case "relation.remove":
		from, to, edge := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}, domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}, strArg(args, "edge")
		if err := d.store.Unrelate(ctx, from, edge, to); err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Unrelated %s -[%s]-> %s", from, edge, to)}, true, nil

	case "record.graph":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		g, err := d.store.ConnectedGraph(ctx, ref, cmp.Or(max(0, intArg(args, "depth")), 2))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s: %d direct, %d indirect connected record(s)", ref, len(g.Direct), len(g.Indirect)), Data: g}, true, nil

	case "relation.list":
		rels, err := d.store.Related(ctx, domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}, strArg(args, "edge"))
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d relation(s)", len(rels)), Data: rels}, true, nil

	case "noun.define":
		kind := strings.ToLower(strArg(args, "kind"))
		if kind == "" {
			return Result{}, true, errors.New("kind is required")
		}
		plural := cmp.Or(strArg(args, "plural"), strings.ToUpper(kind[:1])+kind[1:]+"s")
		label := strArg(args, "labelProp")
		rec, err := d.store.Upsert(ctx, "noun", kind, map[string]any{
			"title": plural, "labelProp": label, "plural": plural,
			"icon": cmp.Or(strArg(args, "icon"), "◆"), "color": cmp.Or(strArg(args, "color"), "cyan"),
			"minorMode": strArg(args, "minorMode"), "description": strArg(args, "description"),
			"columns":    []string{label, "status"},
			"properties": []map[string]any{{"name": label, "type": "string"}, {"name": "status", "type": "string"}},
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
		rec, err := d.store.AddMissingAction(ctx, kind, strings.TrimSpace(strArg(args, "title")), strings.TrimSpace(strArg(args, "details")))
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

func (d *Dispatcher) archiveSubtreeBatch(ctx context.Context, actionID string, ref domain.Ref, childLabel string, postOrder []domain.Record) (Result, bool, error) {
	if len(postOrder) <= 1 {
		return Result{}, false, nil
	}
	refs := make([]domain.Ref, len(postOrder))
	for i, r := range postOrder {
		refs[i] = r.Ref()
	}
	archived, err := d.store.ArchiveBatch(ctx, refs)
	if err != nil {
		return Result{}, true, err
	}
	if len(archived) == 0 {
		return Result{}, false, nil
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Archived %s + %d %s(s) bottom-up (u to undo all %d)", ref, len(archived)-1, childLabel, len(archived)),
		Done:     archived[len(archived)-1],
	}, true, nil
}
