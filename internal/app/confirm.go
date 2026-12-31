package app

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch/stopidle"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/pipeline"
)

// confirmOrRunAction uses the shared confirmation dialog for destructive actions.
func (a *App) confirmOrRunAction(actionID string, args map[string]any) {
	sp, ok := a.catalog.Get(actionID)
	if ok && sp.AlwaysAsks { // it opens its own question, with the facts of that moment
		a.runAction(actionID, args)
		return
	}
	if ok && sp.ID == "lane.archive_finished" && strings.TrimSpace(domain.FormatValue(args["id"])) == "" {
		forest, policy := a.ui.activeLaneForestForArchive(args)
		if len(forest.ArchivableTrees(policy)) == 0 {
			doneUnmerged := 0
			for _, tr := range forest.Trees() {
				if !tr.Archivable(policy) && tr.AllWorkDone() {
					doneUnmerged++
				}
			}
			msg := "No fully merged lane trees to archive"
			if doneUnmerged > 0 {
				msg = fmt.Sprintf("No fully merged lane trees to archive (%d done %s still unmerged)", doneUnmerged, pluralConfirmWord(doneUnmerged, "tree", "trees"))
			}
			a.ui.setStatus(msg, false)
			return
		}
	}
	if ok && sp.Destructive && domain.Truthy(args["dryRun"]) {
		a.runAction(actionID, args)
		return
	}
	if ok && sp.ID == "pane.stop_idle" {
		if msg, nothing := stopidle.NothingIdle(context.Background(), a.store, a.mux, args); nothing {
			a.ui.setStatus(msg, false)
			return
		}
	}
	if ok && isUndoConfirmAction(sp.ID) {
		if sp.ID == "record.undo" && a.HasPendingPaneArchive() {
			a.runAction(actionID, args)
			return
		}
		if _, hasTarget := a.peekUndoTarget(sp.ID, args); !hasTarget {
			a.runAction(actionID, args)
			return
		}
	}
	if ok && a.ui.asksFirst(sp, 1) {
		a.openConfirmForAction(sp, args)
		return
	}
	returnModal := a.ui.currentOverlay()
	a.runAction(actionID, args)
	if ok && sp.Destructive && (returnModal == overlayTasks || returnModal == overlayToday || returnModal == overlayChecklist) && a.ui.currentOverlay() == returnModal {
		a.refreshCacheIfNeeded()
		if f, has := a.modalFacts(returnModal); has && !f.Editing {
			a.tellModal(returnModal, page.Select{Index: f.Cursor.At})
		}
	}
}

func (a *App) openConfirmForAction(sp catalog.ActionSpec, args map[string]any) {
	returnModal := a.ui.currentOverlay()
	keepTaskModal := returnModal == overlayTasks || returnModal == overlayToday || returnModal == overlayChecklist
	targetKind, targetID := a.confirmTargetRef(sp, args)
	opts := a.confirmOptions(sp, args, targetKind, targetID)
	argsCopy := map[string]any{}
	for k, v := range args {
		argsCopy[k] = v
	}

	a.openDialog(overlayConfirm, confirm.Spec(opts), func(answer any) {
		switch answer.(type) {
		case confirm.Accepted:
			a.runAction(sp.ID, argsCopy)
		case confirm.Cancelled:
			a.ui.setStatus("Cancelled", false)
		}
		if keepTaskModal && !a.over.dialogOpen() {
			a.refreshCacheIfNeeded()
			if a.ui.currentOverlay() != returnModal {
				a.openModal(returnModal, page.Show{})
			}
			if f, ok := a.modalFacts(returnModal); ok && !f.Editing {
				a.tellModal(returnModal, page.Select{Index: f.Cursor.At})
			}
		}
	})
}

// confirmOptions are the words of the question for one target.
func (a *App) confirmOptions(sp catalog.ActionSpec, args map[string]any, targetKind, targetID string) confirm.Options {
	targetLabel, targetMeta, targetIcon, targetColor := sp.ConfirmTarget, "", "◆", "amber"
	if targetLabel == "" {
		targetLabel, targetMeta, targetIcon, targetColor = a.describeConfirmTarget(targetKind, targetID)
	} else {
		var params []string
		for _, param := range sp.Params {
			if value := domain.FormatValue(args[param.Name]); value != "" {
				params = append(params, domain.HumanName(param.Name)+" "+value)
			}
		}
		targetMeta = strings.Join(params, " · ")
	}

	title := "Confirm " + sp.Title
	badge := "CONFIRM"
	confirmLabel := sp.Title
	if sp.ShortLabel != "" {
		confirmLabel = strings.ToUpper(sp.ShortLabel[:1]) + sp.ShortLabel[1:]
	}
	body := sp.Description
	hardDanger := sp.Destructive && sp.ConfirmTarget != ""

	switch sp.ID {
	case "record.delete":
		permanent := domain.Truthy(args["permanent"])
		if permanent {
			title = "Confirm Permanent Delete"
			badge = "DANGER"
			confirmLabel = "Delete Permanently"
			body = "Permanently delete this record and its relations from the store? (Undoable with u until the database is reset.)"
			hardDanger = true
		} else {
			title = "Confirm Archive"
			badge = "ARCHIVE"
			confirmLabel = "Archive"
			if targetKind == "pane" {
				body = "Archive this pane and close its live PTY? The pane record, turns, and relations stay preserved in the archive (press u to undo)."
			} else if targetKind == "lane" && targetID != "" {
				var active []domain.Record
				for _, l := range a.ui.cachedLanes() {
					if !l.BoolProp("archived") {
						active = append(active, l)
					}
				}
				if subCount := len(domain.BuildLaneForest(active).PostOrder(targetID)) - 1; subCount > 0 {
					body = fmt.Sprintf("Archive this lane and its %d sublane(s) bottom-up (leaves first)? All %d lanes stay preserved in the archive — press u to undo the whole tree.", subCount, subCount+1)
				} else {
					body = "Archive this record? It will be hidden from active views while preserving all properties and relations. Press u to undo or restore it anytime."
				}
			} else if targetKind == "task" && targetID != "" && a.ui.settingBool("task.cascade_archive", true) {
				var active []domain.Record
				for _, tk := range a.ui.allCachedTasks() {
					if !tk.BoolProp("archived") {
						active = append(active, tk)
					}
				}
				if subCount := len(domain.TaskSubtreePostOrder(active, targetID, nil)) - 1; subCount > 0 {
					body = fmt.Sprintf("Archive this task and its %d subtask(s) bottom-up (leaves first)? All %d tasks stay preserved in the archive — press u to undo the whole tree.", subCount, subCount+1)
				} else {
					body = "Archive this record? It will be hidden from active views while preserving all properties and relations. Press u to undo or restore it anytime."
				}
			} else {
				body = "Archive this record? It will be hidden from active views while preserving all properties and relations. Press u to undo or restore it anytime."
			}
		}
	case "pane.stop":
		title = "Confirm Stop Pane"
		badge = "STOP PANE"
		confirmLabel = "Stop Pane"
		body = "Terminate the running PTY process in this pane? The pane record, turns, and relations stay preserved."
		hardDanger = true
	case "pipeline.cancel":
		title = "Confirm Cancel Pipeline Run"
		badge = "CANCEL RUN"
		confirmLabel = "Cancel Run"
		body = "Stop the active stage pane and cancel this pipeline run?"
		hardDanger = true
	case "helper.stop":
		title, badge, confirmLabel = "Stop This AI Call", "STOP", "Stop"
		targetLabel, targetMeta, body = a.guide.helperToStop(domain.FormatValue(args["number"]))
	case "worktree.cleanup":
		title = "Confirm Worktree Cleanup"
		badge = "CLEANUP"
		confirmLabel = "Clean Up Worktree"
		body = a.lib.worktreeCleanupQuestion(targetID, domain.Truthy(args["force"]))
		hardDanger = true
	case "lane.archive_finished":
		title = "Archive Merged Lane Trees"
		badge = "ARCHIVE"
		confirmLabel = "Archive Merged"
		targetIcon = "⎇"
		targetColor = "teal"
		targetLabel, targetMeta, body = a.ui.laneArchiveConfirmSummary(args)
	case "pane.stop_idle":
		title, badge, confirmLabel, targetIcon, targetColor = "Stop Idle Panes", "STOP", "Stop idle", "▸", "cyan"
		sel, _ := stopidle.SelectIdlePanes(context.Background(), a.store, a.mux, args)
		targetLabel, targetMeta, body = stopidle.StopIdleConfirmSummary(sel)
	case "record.undo", "record.undo_other", "record.undo_node", "record.undo_goto":
		title, badge, confirmLabel, targetLabel, targetMeta, targetIcon, targetColor, body = a.undoConfirmSummary(sp.ID, args)
	}

	return confirm.Options{
		Title:        title,
		Badge:        badge,
		TargetLabel:  targetLabel,
		TargetMeta:   targetMeta,
		TargetIcon:   targetIcon,
		TargetColor:  targetColor,
		Body:         body,
		ConfirmLabel: confirmLabel,
		CancelLabel:  "Cancel",
		HardDanger:   hardDanger,
	}
}

func (u *uiState) activeLaneForestForArchive(args map[string]any) (domain.LaneForest, domain.LaneArchivePolicy) {
	var active []domain.Record
	for _, l := range u.cachedLanes() {
		if !l.BoolProp("archived") {
			active = append(active, l)
		}
	}
	policy := domain.LaneArchivePolicy{AllowCancelled: domain.Truthy(args["includeCancelled"])}
	return domain.BuildLaneForest(active), policy
}

func (u *uiState) laneArchiveConfirmSummary(args map[string]any) (label, meta, body string) {
	forest, policy := u.activeLaneForestForArchive(args)
	if explicitID := strings.TrimSpace(domain.FormatValue(args["id"])); explicitID != "" {
		if tree, ok := forest.TreeFor(explicitID); ok {
			rootTitle := cmp.Or(strings.TrimSpace(tree.Root().Title()), "Untitled lane")
			n := len(tree.Nodes())
			return rootTitle,
				fmt.Sprintf("merged lane tree · %d %s", n, pluralConfirmWord(n, "lane", "lanes")),
				fmt.Sprintf("Archive merged lane tree %q (%d %s total)? Partial or done-only trees are never touched. Press u to undo all %d at once.", rootTitle, n, pluralConfirmWord(n, "lane", "lanes"), n)
		}
	}
	archivable := forest.ArchivableTrees(policy)
	totalLanes := 0
	titles := make([]string, 0, len(archivable))
	for _, tr := range archivable {
		totalLanes += len(tr.Nodes())
		titles = append(titles, cmp.Or(strings.TrimSpace(tr.Root().Title()), "Untitled lane"))
	}
	shown := titles[:min(4, len(titles))]
	titleList := strings.Join(shown, ", ")
	if len(titles) > 4 {
		titleList += fmt.Sprintf(" (+%d more)", len(titles)-4)
	}
	treeWord := pluralConfirmWord(len(archivable), "tree", "trees")
	laneWord := pluralConfirmWord(totalLanes, "lane", "lanes")
	label = fmt.Sprintf("%d merged lane %s", len(archivable), treeWord)
	meta = fmt.Sprintf("%d %s total", totalLanes, laneWord)
	body = fmt.Sprintf("Archive %d merged lane %s (%d %s total): %s.\n\nPartial or done-only trees are never touched. Press u to undo all %d at once.", len(archivable), treeWord, totalLanes, laneWord, titleList, totalLanes)
	return label, meta, body
}

func pluralConfirmWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

type undoPreview struct {
	node      domain.UndoNode
	isRoot    bool
	up, down  int
	hasTarget bool
}

func isUndoConfirmAction(actionID string) bool {
	switch actionID {
	case "record.undo", "record.undo_other", "record.undo_node", "record.undo_goto":
		return true
	default:
		return false
	}
}

func (a *App) loadUndoTreeForConfirm(ctx context.Context) (domain.UndoTreeSnapshot, map[string]domain.UndoNode, bool) {
	if a.store == nil {
		return domain.UndoTreeSnapshot{}, nil, false
	}
	tree, err := a.store.UndoTree(ctx, 200)
	if err != nil {
		return domain.UndoTreeSnapshot{}, nil, false
	}
	if tree.Total > len(tree.Nodes) {
		if full, ferr := a.store.UndoTree(ctx, tree.Total); ferr == nil {
			tree = full
		}
	}
	byID := make(map[string]domain.UndoNode, len(tree.Nodes))
	for _, n := range tree.Nodes {
		byID[n.ID] = n
	}
	return tree, byID, true
}

func (a *App) peekUndoTarget(actionID string, args map[string]any) (undoPreview, bool) {
	ctx := context.Background()
	tree, byID, ok := a.loadUndoTreeForConfirm(ctx)
	if !ok {
		return undoPreview{}, false
	}
	switch actionID {
	case "record.undo":
		userOnly := a.store.SettingBool(ctx, domain.UndoUserOnlySetting, true)
		seen := map[string]bool{}
		for id := tree.CurrentID; id != "" && !seen[id]; {
			seen[id] = true
			n, exists := byID[id]
			if !exists {
				break
			}
			if !userOnly || n.IsUserTriggered() {
				return undoPreview{node: n, hasTarget: true}, true
			}
			id = n.ParentID
		}
		return undoPreview{}, false

	case "record.undo_other":
		want := strings.ToLower(strings.TrimSpace(domain.FormatValue(args["origin"])))
		if want != "" {
			norm := domain.NormalizeMutationOrigin(want)
			if norm == "" || norm == domain.MutationOriginUser {
				return undoPreview{}, false
			}
			want = norm
		}
		seen := map[string]bool{}
		for id := tree.CurrentID; id != "" && !seen[id]; {
			seen[id] = true
			n, exists := byID[id]
			if !exists {
				break
			}
			if !n.IsUserTriggered() && (want == "" || strings.EqualFold(strings.TrimSpace(n.Origin), want)) {
				return undoPreview{node: n, hasTarget: true}, true
			}
			id = n.ParentID
		}
		return undoPreview{}, false

	case "record.undo_node":
		nodeID := strings.TrimSpace(domain.FormatValue(args["nodeId"]))
		if nodeID == "" || nodeID == "root" {
			return undoPreview{}, false
		}
		n, exists := byID[nodeID]
		if !exists {
			return undoPreview{}, false
		}
		return undoPreview{node: n, hasTarget: true}, true

	case "record.undo_goto":
		targetID := strings.TrimSpace(domain.FormatValue(args["nodeId"]))
		if targetID == "root" {
			targetID = ""
		}
		if targetID == tree.CurrentID {
			return undoPreview{}, false
		}
		parentOf := make(map[string]string, len(tree.Nodes))
		for _, n := range tree.Nodes {
			parentOf[n.ID] = n.ParentID
		}
		if targetID == "" {
			up, down := domain.UndoPath(parentOf, tree.CurrentID, "")
			return undoPreview{isRoot: true, up: len(up), down: len(down), hasTarget: true}, true
		}
		n, exists := byID[targetID]
		if !exists {
			return undoPreview{}, false
		}
		up, down := domain.UndoPath(parentOf, tree.CurrentID, targetID)
		return undoPreview{node: n, up: len(up), down: len(down), hasTarget: true}, true
	}
	return undoPreview{}, false
}

func (a *App) undoConfirmSummary(actionID string, args map[string]any) (title, badge, confirmLabel, targetLabel, targetMeta, targetIcon, targetColor, body string) {
	targetIcon = "⎇"
	targetColor = "amber"
	pv, ok := a.peekUndoTarget(actionID, args)
	if !ok {
		return "Confirm Undo", "UNDO", "Undo", "Last change", "", targetIcon, targetColor, "Revert this change along the undo tree?"
	}
	if !pv.isRoot && pv.node.Ref.Kind != "" {
		for _, sc := range a.ui.cachedSchemas() {
			if sc.Kind == pv.node.Ref.Kind {
				if sc.Icon != "" {
					targetIcon = sc.Icon
				}
				if sc.Color != "" {
					targetColor = sc.Color
				}
				break
			}
		}
	}

	summary := cmp.Or(strings.TrimSpace(pv.node.Summary), pv.node.Kind, "Last change")
	targetDesc := a.undoNodeTargetDesc(pv.node)
	originMeta := undoNodeOriginMeta(pv.node, time.Now())
	whatLine := "What: " + summary
	if targetDesc != "" {
		whatLine = fmt.Sprintf("What: %s on %s", summary, targetDesc)
	}

	switch actionID {
	case "record.undo":
		title, badge, confirmLabel = "Confirm Undo", "UNDO", "Undo"
		targetLabel = summary
		targetMeta = joinConfirmMeta(targetDesc, originMeta)
		body = whatLine + "\n" + originMeta + "\n\nRevert this change along the undo tree?"
	case "record.undo_other":
		title, badge, confirmLabel = "Confirm Undo Other", "UNDO OTHER", "Undo Other"
		targetLabel = summary
		targetMeta = joinConfirmMeta(targetDesc, originMeta)
		body = whatLine + "\n" + originMeta + "\n\nRevert this non-user change without disturbing user edits?"
	case "record.undo_node":
		title, badge, confirmLabel = "Confirm Undo Single Node", "UNDO NODE", "Undo Node"
		targetLabel = summary
		targetMeta = joinConfirmMeta(targetDesc, originMeta)
		body = whatLine + "\n" + originMeta + "\n\nApply only this node's reverse delta on top of the current state?"
	case "record.undo_goto":
		title, badge, confirmLabel = "Confirm Walk Undo Tree", "UNDO WALK", "Walk Here"
		steps := undoWalkStepSummary(pv.up, pv.down)
		if pv.isRoot {
			targetLabel = "Origin (initial state)"
			targetMeta = steps
			body = fmt.Sprintf("Walk back to the initial root state (%s)?", steps)
		} else {
			targetLabel = summary
			targetMeta = joinConfirmMeta(targetDesc, originMeta, steps)
			body = fmt.Sprintf("%s\n%s\n\nWalk here (%s)?", whatLine, originMeta, steps)
		}
	}
	return title, badge, confirmLabel, targetLabel, targetMeta, targetIcon, targetColor, body
}

func (a *App) undoNodeTargetDesc(n domain.UndoNode) string {
	recTitle := strings.TrimSpace(n.RecordTitle)
	if (recTitle == "" || recTitle == n.Ref.ID) && !n.Ref.IsZero() && a.store != nil {
		if rec, err := a.stored(context.Background(), n.Ref); err == nil {
			if lbl := strings.TrimSpace(recordLabel(rec, a.ui.schemaFor(n.Ref.Kind).EffectiveLabelProp())); lbl != "" {
				recTitle = lbl
			}
		}
	}
	if recTitle == "" {
		recTitle = strings.TrimSpace(n.Ref.ID)
	}
	switch {
	case n.Ref.Kind != "" && recTitle != "":
		return n.Ref.Kind + ":" + recTitle
	case n.Ref.Kind != "":
		return n.Ref.Kind
	default:
		return recTitle
	}
}

func undoNodeOriginMeta(n domain.UndoNode, now time.Time) string {
	origin := strings.ToLower(strings.TrimSpace(n.Origin))
	if origin == "" {
		origin = domain.MutationOriginUser
	}
	originPart := "origin: " + origin
	if detail := strings.TrimSpace(n.OriginDetail); detail != "" && !strings.EqualFold(detail, origin) {
		originPart += " (" + detail + ")"
	}
	if !n.CreatedAt.IsZero() {
		return originPart + " · " + domain.Ago(n.CreatedAt, now)
	}
	return originPart
}

func undoWalkStepSummary(up, down int) string {
	switch {
	case up > 0 && down == 0:
		return fmt.Sprintf("%d %s back", up, pluralConfirmWord(up, "undo", "undos"))
	case up == 0 && down > 0:
		return fmt.Sprintf("%d %s forward", down, pluralConfirmWord(down, "redo", "redos"))
	case up > 0 && down > 0:
		return fmt.Sprintf("%d %s + %d %s across branch", up, pluralConfirmWord(up, "undo", "undos"), down, pluralConfirmWord(down, "redo", "redos"))
	default:
		return "0 steps"
	}
}

func joinConfirmMeta(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// worktreeCleanupQuestion says what goes with a worktree. By force that can be work that is
// nowhere else, so it is counted now.
func (l *library) worktreeCleanupQuestion(id string, force bool) string {
	const ask = "Remove this git worktree and its branch from disk?"
	if !force {
		return ask
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wt, err := l.store.Get(ctx, domain.Ref{Kind: "worktree", ID: id})
	if err != nil {
		return ask
	}
	path := domain.ResolveCwd(wt.StringProp("path"))
	if _, err := os.Stat(path); err != nil {
		return ask + "\n\nIts folder is gone already."
	}
	u, err := gittrack.WhatIsUnsaved(ctx, path, wt.StringProp("branch"), cmp.Or(wt.StringProp("baseBranch"), "main"))
	if err != nil {
		return ask + "\n\nMabuchii could not read what is unsaved in it: " + err.Error() + "\nWithout a copy nothing is removed."
	}
	text := ask + "\n\nEverything in it is committed and merged."
	if u.Any() {
		text = ask + "\n\nThis goes with it: " + pipeline.UnsavedText(u) + ".\n\nA copy is made first, in the git store of the repo under " + gittrack.KeptRefs + ". If that fails, nothing is removed."
	}
	if len(u.Repos) > 0 {
		text += "\n\nIn folders that git ignores are git repos of their own. They go too, and no copy has their commits: " + strings.Join(u.Repos, ", ") + "."
	}
	if not := pipeline.NotKeptText(u); not != "" {
		text += "\n\nNot kept: " + not + "."
	}
	return text
}

func (a *App) confirmTargetRef(sp catalog.ActionSpec, args map[string]any) (string, string) {
	kind := domain.FormatValue(args["kind"])
	id := domain.FormatValue(args["id"])
	if id == "" {
		if runID := domain.FormatValue(args["runId"]); runID != "" {
			kind = "run"
			id = runID
		}
	}
	if kind == "" {
		switch sp.Noun {
		case "pane", "worktree", "pipeline", "task", "step", "run":
			kind = sp.Noun
		}
	}
	if id == "" {
		if rec, ok := a.focusedRecord(); ok {
			if kind == "" {
				kind = rec.Kind
			}
			id = rec.ID
		}
	}
	return kind, id
}

func (a *App) describeConfirmTarget(kind, id string) (label, meta, icon, color string) {
	icon = "◆"
	color = "amber"
	if kind != "" {
		for _, sc := range a.ui.cachedSchemas() {
			if sc.Kind == kind {
				if sc.Icon != "" {
					icon = sc.Icon
				}
				if sc.Color != "" {
					color = sc.Color
				}
				break
			}
		}
	}
	if kind != "" && id != "" {
		if rec, err := a.stored(context.Background(), domain.Ref{Kind: kind, ID: id}); err == nil {
			prop := a.ui.schemaFor(kind).EffectiveLabelProp()
			label = recordLabel(rec, prop)
			meta = kind
			if st := rec.StringProp("status"); st != "" {
				meta += " · " + st
			} else if st := rec.StringProp("runStatus"); st != "" {
				meta += " · " + st
			}
			return label, meta, icon, color
		}
		if kind == "pane" && a.mux != nil {
			if p, ok := a.livePane(id); ok {
				label = p.Title
				if label == "" {
					label = "Live Pane"
				}
				meta = "pane · " + p.Status
				return label, meta, icon, color
			}
		}
	}
	if rec, ok := a.focusedRecord(); ok {
		prop := a.ui.schemaFor(rec.Kind).EffectiveLabelProp()
		label = recordLabel(rec, prop)
		meta = rec.Kind
		if st := rec.StringProp("status"); st != "" {
			meta += " · " + st
		} else if st := rec.StringProp("runStatus"); st != "" {
			meta += " · " + st
		}
		return label, meta, icon, color
	}
	if kind != "" {
		return kind, kind, icon, color
	}
	return "Selected item", "", icon, color
}

func (a *App) openRestorePicker() {
	recs, err := a.store.List(context.Background(), domain.Query{
		IncludeArchived: true,
		Filters:         map[string]string{"archived": "true"},
	})
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		return
	}
	if len(recs) == 0 {
		a.ui.setStatus("No archived records to restore", false)
		return
	}
	items := make([]picker.Item, 0, len(recs))
	for _, rec := range recs {
		prop := a.ui.schemaFor(rec.Kind).EffectiveLabelProp()
		detail := rec.StringProp("archivedAt")
		if detail != "" {
			detail = "archived " + detail
		}
		_, _, col := a.ui.nounStyle(rec.Kind, a.ui.currentPalette())
		items = append(items, picker.Item{
			ID:     rec.Kind + "\x00" + rec.ID,
			Label:  recordLabel(rec, prop),
			Badge:  rec.Kind,
			Detail: detail,
			Color:  col,
		})
	}
	a.openPicker("Restore Archived Record", "Fuzzy search archived records (Enter to restore)", items, func(chosen picker.Item) {
		kind, id, ok := strings.Cut(chosen.ID, "\x00")
		if !ok || kind == "" || id == "" {
			return
		}
		a.runAction("record.restore", map[string]any{"kind": kind, "id": id})
	})
}

func (a *App) confirmPageEffect(p page.Page, answer func(any), e page.Confirm) {
	a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{
		Title: e.Title, TargetLabel: e.Target, TargetMeta: e.Detail, Body: e.Body,
		ConfirmLabel: e.ConfirmLabel, CancelLabel: e.CancelLabel,
	}), func(result any) {
		if _, ok := result.(confirm.Accepted); ok {
			a.applyPageEffects(p, answer, []page.Effect{e.Then})
		}
	})
}
