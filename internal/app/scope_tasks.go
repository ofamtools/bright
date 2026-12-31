package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/app/autofill"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/store/projectnorm"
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
	return autofill.ApplyScopeProps(spec, props)
}

// scopeJoin is what makes a new task belong to the active scope, so that it does not vanish from what
// the owner looks at. It is worked out in the window; saving it asks nothing of the window.
type scopeJoin struct {
	task    domain.Ref
	patch   map[string]any
	project string
	scope   string // names the task itself, when the scope is a list of tasks
}

// joinsScope mirrors the auto-assignment of Today mode. With withoutProject the owner chose no
// project for the task, so the scope does not add its own.
func (a *App) joinsScope(change optimistic.Change, withoutProject bool) scopeJoin {
	rec, ok := change.Made(time.Now())
	if !ok {
		return scopeJoin{}
	}
	return a.lib.scopeJoin(rec, withoutProject)
}

func (l *library) scopeJoin(rec domain.Record, withoutProject bool) scopeJoin {
	if rec.Kind != "task" || rec.ID == "" {
		return scopeJoin{}
	}
	spec, needed := l.scopeNeedsMembership(rec.StringProp("parentId"))
	if !needed || l.scopeMatches(rec) {
		return scopeJoin{}
	}
	patch, project, bind := autofill.ScopePatch(spec, rec)
	delete(patch, "projectId") // the project comes with the one in_project edge
	if withoutProject {
		project = ""
	}
	scope := ""
	if bind {
		scope = spec.ID
	}
	return scopeJoin{task: rec.Ref(), patch: patch, project: project, scope: scope}
}

func (j scopeJoin) isEmpty() bool { return len(j.patch) == 0 && j.project == "" && j.scope == "" }

// shown is the change that makes the task, with that.
func (j scopeJoin) shown(change optimistic.Change) optimistic.Change {
	if j.isEmpty() {
		return change
	}
	change = change.Also(j.patch)
	if j.project != "" {
		change = change.Also(map[string]any{"projectId": j.project}).Link(j.task, "in_project", domain.Ref{Kind: "project", ID: j.project})
	}
	if j.scope != "" {
		change = change.Link(domain.Ref{Kind: "scope", ID: j.scope}, "includes", j.task)
	}
	return change
}

func (j scopeJoin) save(ctx context.Context, st *store.Store) {
	if j.isEmpty() {
		return
	}
	if j.project != "" {
		if rec, err := st.Get(ctx, j.task); err == nil {
			_, _ = projectnorm.SyncSingleProject(ctx, st, rec, j.project)
		}
	}
	if len(j.patch) > 0 {
		_, _ = st.Patch(ctx, j.task, j.patch)
	}
	if j.scope != "" {
		bindTaskToScope(ctx, st, j.scope, j.task)
	}
}

func bindTaskToScope(ctx context.Context, st *store.Store, scopeID string, task domain.Ref) {
	rec, err := st.Get(ctx, domain.Ref{Kind: "scope", ID: scopeID})
	if err != nil || rec.BoolProp("archived") {
		return
	}
	if ids := domain.ParseScope(rec).TaskIDs; !slices.Contains(ids, task.ID) {
		_, _ = st.Patch(ctx, rec.Ref(), map[string]any{"taskIds": append(slices.Clone(ids), task.ID)})
	}
	_, _ = st.Relate(ctx, rec.Ref(), "includes", task, nil)
}

// applyActiveScopeToTaskRecord is for a task that is saved already.
func (a *App) applyActiveScopeToTaskRecord(ctx context.Context, rec domain.Record, withoutProject bool) {
	if a.store == nil {
		return
	}
	if join := a.lib.scopeJoin(rec, withoutProject); !join.isEmpty() {
		join.save(ctx, a.store)
		a.reloadCache()
	}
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
	case a.ui.tasksModalOpen() || a.ui.onPage(pageTasks):
		a.tellTasks(tasks.Move(actionID, count))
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
		if a.ui.tasksModalOpen() || a.ui.onPage(pageTasks) {
			a.tellTasks(page.Show{Record: fresh})
		}
	}
}
