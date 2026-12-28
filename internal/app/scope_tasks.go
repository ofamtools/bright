package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
	"bright/internal/page/tasks"
)

func (u *uiState) scopeIncludesSubtasks() bool {
	return u.settingBool(domain.ScopeIncludesSubtasksSetting, u.settingBool(domain.IncludeSubtasksSetting, true))
}

func (u *uiState) allCachedTasks() []domain.Record {
	if tree := u.cachedTaskTree(); len(tree) > 0 {
		return tree
	}
	return u.cachedTasks()
}

func (l *library) taskOrAncestorMatchesScope(taskID string) bool {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return false
	}
	all := l.ui.allCachedTasks()
	byID := make(map[string]domain.Record, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}
	visited := map[string]bool{}
	for cur := taskID; cur != "" && !visited[cur]; {
		visited[cur] = true
		rec, ok := byID[cur]
		if !ok {
			if stored, sok := l.storedRecord(domain.Ref{Kind: "task", ID: cur}); sok {
				rec = stored
			} else {
				break
			}
		}
		if l.scopeMatches(rec) {
			return true
		}
		cur = strings.TrimSpace(rec.StringProp("parentId"))
	}
	return false
}

// scopeNeedsMembership returns the active non-empty scope when a new or pasted
// task under parentID needs explicit membership properties stamped onto it so
// it stays visible inside the active scope (mirroring Today mode's markNeeded).
func (l *library) scopeNeedsMembership(parentID string) (domain.ScopeSpec, bool) {
	spec, ok := l.activeScopeSpec()
	if !ok || spec.IsEmpty() {
		return domain.ScopeSpec{}, false
	}
	if parentID != "" && l.ui.scopeIncludesSubtasks() && l.taskOrAncestorMatchesScope(parentID) {
		return domain.ScopeSpec{}, false
	}
	return spec, true
}

// applyActiveScopeToNewTaskProps populates projectId / tags on props before
// task creation when an active workspace scope requires them. It returns any
// project IDs to relate via `in_project` and an optional scope ID when the
// scope only binds explicit taskIds.
func (l *library) applyActiveScopeToNewTaskProps(props map[string]any, parentID string) (extraProjects []string, bindTaskScopeID string) {
	spec, needed := l.scopeNeedsMembership(parentID)
	if !needed {
		return nil, ""
	}
	if len(spec.ProjectIDs) > 0 {
		curProj := strings.TrimSpace(domain.FormatValue(props["projectId"]))
		if !slices.Contains(spec.ProjectIDs, curProj) {
			props["projectId"] = spec.ProjectIDs[0]
			extraProjects = append(extraProjects, spec.ProjectIDs[0])
		}
	}
	if len(spec.Tags) > 0 {
		tags := domain.Strings(props["tags"])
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
		props["tags"] = tags
	}
	if len(spec.TaskIDs) > 0 && len(spec.ProjectIDs) == 0 && len(spec.Tags) == 0 {
		bindTaskScopeID = spec.ID
	}
	return extraProjects, bindTaskScopeID
}

func (l *library) bindTaskToScopeRecord(ctx context.Context, scopeID string, taskRef domain.Ref) {
	if scopeID == "" || taskRef.ID == "" || l.store == nil {
		return
	}
	scRec, err := l.store.Get(ctx, domain.Ref{Kind: "scope", ID: scopeID})
	if err != nil || scRec.BoolProp("archived") {
		return
	}
	spec := domain.ParseScope(scRec)
	if !slices.Contains(spec.TaskIDs, taskRef.ID) {
		next := append(append([]string(nil), spec.TaskIDs...), taskRef.ID)
		_, _ = l.store.Patch(ctx, scRec.Ref(), map[string]any{"taskIds": next})
	}
	_, _ = l.store.Relate(ctx, scRec.Ref(), "includes", taskRef, nil)
}

// applyActiveScopeToTaskRecord ensures a newly created or pasted task belongs to
// the currently active workspace scope (mirroring Today mode's auto-assignment).
func (a *App) applyActiveScopeToTaskRecord(ctx context.Context, rec domain.Record) {
	if rec.Kind != "task" || rec.ID == "" || a.store == nil {
		return
	}
	spec, needed := a.lib.scopeNeedsMembership(rec.StringProp("parentId"))
	if !needed {
		return
	}
	if a.lib.scopeMatches(rec) {
		return
	}
	patch := map[string]any{}
	if len(spec.ProjectIDs) > 0 {
		curProj := strings.TrimSpace(rec.StringProp("projectId"))
		if !slices.Contains(spec.ProjectIDs, curProj) {
			patch["projectId"] = spec.ProjectIDs[0]
			_, _ = a.store.Relate(ctx, rec.Ref(), "in_project", domain.Ref{Kind: "project", ID: spec.ProjectIDs[0]}, nil)
		}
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
		_, _ = a.store.Patch(ctx, rec.Ref(), patch)
	}
	if len(spec.TaskIDs) > 0 && len(spec.ProjectIDs) == 0 && len(spec.Tags) == 0 {
		a.lib.bindTaskToScopeRecord(ctx, spec.ID, rec.Ref())
	}
	a.reloadCache()
}

// openTaskMovePicker opens the interactive tree-move picker for task.move,
// offering quick position shortcuts (up, down, top, bottom before Done, Done +
// subtasks, top-level root) plus every valid non-descendant target parent task.
func (a *App) openTaskMovePicker(rec domain.Record) {
	all := a.ui.allCachedTasks()
	descendants := domain.TaskDescendantSet(all, rec.ID)
	curParent := strings.TrimSpace(rec.StringProp("parentId"))

	items := []picker.Item{
		{ID: "__move_up__", Label: "↑ Move up", Badge: "K", Detail: "Shove up one position among siblings", Color: "cyan"},
		{ID: "__move_down__", Label: "↓ Move down", Badge: "J", Detail: "Shove down one position among siblings", Color: "cyan"},
		{ID: "__move_top__", Label: "⤒ Move to top", Badge: "TOP", Detail: "Move to top of sibling list", Color: "amber"},
		{ID: "__move_bottom__", Label: "⤓ Move to bottom (before Done)", Badge: "BOT", Detail: "Move to end of active list, right before Done", Color: "amber"},
		{ID: "__move_done__", Label: "✓ Move to Done list (+ subtasks)", Badge: "D", Detail: "Mark task and all subtasks done and place in Done", Color: "emerald"},
	}
	if curParent != "" {
		items = append(items, picker.Item{
			ID:     "__move_root__",
			Label:  "↖ Move to top level (root)",
			Badge:  "ROOT",
			Detail: "Detach from current parent and make a top-level task",
			Color:  "violet",
		})
	}
	for _, t := range all {
		if t.ID == rec.ID || descendants[t.ID] || t.BoolProp("archived") {
			continue
		}
		if t.BoolProp("spacer") && strings.TrimSpace(t.StringProp("title")) == "" {
			continue
		}
		lvl := max(1, t.IntProp("level"))
		indent := strings.Repeat("  ", lvl-1)
		title := t.StringProp("title")
		if title == "" {
			title = "(empty task)"
		}
		detail := t.StringProp("status")
		if t.ID == curParent {
			detail += " · current parent"
		}
		items = append(items, picker.Item{
			ID:     t.ID,
			Label:  indent + "↳ Under: " + title,
			Badge:  strings.ToUpper(t.StringProp("priority")),
			Detail: detail,
			Color:  t.StringProp("status"),
		})
	}

	taskID := rec.ID
	title := fmt.Sprintf("Move Task: %s", truncateTitle(rec.Title(), 36))
	a.openPicker(title, "Choose position or target parent in tree (Enter move · Esc cancel)", items, func(chosen picker.Item) {
		switch chosen.ID {
		case "__move_up__":
			a.dispatchTaskMoveFromUI("task.move_up", map[string]any{"id": taskID}, rec)
		case "__move_down__":
			a.dispatchTaskMoveFromUI("task.move_down", map[string]any{"id": taskID}, rec)
		case "__move_top__":
			a.dispatchTaskMoveFromUI("task.move_top", map[string]any{"id": taskID}, rec)
		case "__move_bottom__":
			a.dispatchTaskMoveFromUI("task.move_bottom", map[string]any{"id": taskID}, rec)
		case "__move_done__":
			a.dispatchTaskMoveFromUI("task.move_done", map[string]any{"id": taskID}, rec)
		case "__move_root__":
			_ = a.runAction("task.move", map[string]any{"id": taskID, "toRoot": true})
			a.refreshCacheIfNeeded()
			a.refocusMovedTask(taskID)
		default:
			_ = a.runAction("task.move", map[string]any{"id": taskID, "parentId": chosen.ID})
			a.refreshCacheIfNeeded()
			a.refocusMovedTask(taskID)
		}
	})
}

func (a *App) dispatchTaskMoveFromUI(actionID string, args map[string]any, rec domain.Record) {
	count := (domain.Record{Props: args}).IntProp("count")
	if count < 1 {
		count = max(1, a.ui.currentVimCount())
	}
	switch {
	case a.ui.tasksModalOpen():
		a.tellModal(overlayTasks, tasks.Move(actionID, count))
	case a.ui.onPage(pageTasks):
		a.tell(pageTasks, tasks.Move(actionID, count))
	default:
		callArgs := map[string]any{"id": rec.ID}
		for k, v := range args {
			callArgs[k] = v
		}
		if actionID == "task.move_up" || actionID == "task.move_down" {
			callArgs["count"] = count
			delete(callArgs, "hasCount") // only for ui.motion, no parameter of the move
		}
		_ = a.runAction(actionID, callArgs)
		a.refreshCacheIfNeeded()
		a.refocusMovedTask(rec.ID)
	}
}

func (a *App) refocusMovedTask(taskID string) {
	if taskID == "" {
		return
	}
	if fresh, ok := a.lib.storedRecord(domain.Ref{Kind: "task", ID: taskID}); ok {
		if a.ui.tasksModalOpen() {
			a.tellModal(overlayTasks, page.Show{Record: fresh})
		} else if a.ui.onPage(pageTasks) {
			a.tell(pageTasks, page.Show{Record: fresh})
		}
	}
}
