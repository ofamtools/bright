// Package dispatched provides pure helpers for detecting dispatched parent tasks and their subtasks.
package dispatched

import (
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// CollapseSubtasksSetting controls whether subtasks, child runs, and child panes
// of dispatched parent tasks default-collapse behind accordions across UI surfaces.
const CollapseSubtasksSetting = "ui.collapse_dispatched_subtasks"

// IsTaskDispatched reports whether rec has dispatchedAt set or satisfies hasDispatch.
func IsTaskDispatched(rec domain.Record, hasDispatch func(string) bool) bool {
	return rec.ID != "" && (strings.TrimSpace(rec.StringProp("dispatchedAt")) != "" || (hasDispatch != nil && hasDispatch(rec.ID)))
}

// Ancestor walks parentId up the task tree (cycle-safe) to find the highest strict
// ancestor task with dispatchedAt != "" or hasDispatch(ancestorID). Never returns taskID itself.
func Ancestor(taskID string, tasks map[string]domain.Record, hasDispatch func(string) bool) (string, bool) {
	taskID = strings.TrimSpace(taskID)
	cur, ok := tasks[taskID]
	if taskID == "" || !ok {
		return "", false
	}
	seen, found := map[string]bool{taskID: true}, ""
	for pid := strings.TrimSpace(cur.StringProp("parentId")); pid != "" && !seen[pid]; {
		seen[pid] = true
		parent, exists := tasks[pid]
		if !exists {
			break
		}
		if IsTaskDispatched(parent, hasDispatch) {
			found = pid
		}
		pid = strings.TrimSpace(parent.StringProp("parentId"))
	}
	return found, found != ""
}

// IsSubtask reports whether taskID is a strict descendant of a dispatched task.
func IsSubtask(taskID string, tasks map[string]domain.Record, hasDispatch func(string) bool) bool {
	_, ok := Ancestor(taskID, tasks, hasDispatch)
	return ok
}

// ParentTask walks stored task ancestors and returns the highest dispatched ancestor task ID.
func ParentTask(
	ctx context.Context,
	get func(context.Context, domain.Ref) (domain.Record, error),
	related func(context.Context, domain.Ref, string) ([]domain.Relation, error),
	taskID string,
) (string, bool) {
	if get == nil || taskID == "" {
		return "", false
	}
	byID := map[string]domain.Record{}
	for id := strings.TrimSpace(taskID); id != "" && byID[id].ID == ""; {
		t, err := get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			break
		}
		byID[id] = t
		id = strings.TrimSpace(t.StringProp("parentId"))
	}
	return Ancestor(taskID, byID, func(aid string) bool {
		rels, _ := related(ctx, domain.Ref{Kind: "task", ID: aid}, "")
		return slices.ContainsFunc(rels, func(r domain.Relation) bool {
			return r.From.Kind == "pane" || r.From.Kind == "run" || r.From.Kind == "lane" || r.To.Kind == "pane" || r.To.Kind == "run" || r.To.Kind == "lane"
		})
	})
}
