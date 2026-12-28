package domain

import "strings"

// CollapseDispatchedSubtasksSetting controls whether subtasks, child runs, and child panes
// of dispatched parent tasks default-collapse behind accordions across UI surfaces.
const CollapseDispatchedSubtasksSetting = "ui.collapse_dispatched_subtasks"

// IsTaskDispatched reports whether rec has dispatchedAt set or satisfies hasDispatch.
func IsTaskDispatched(rec Record, hasDispatch func(string) bool) bool {
	return rec.ID != "" && (strings.TrimSpace(rec.StringProp("dispatchedAt")) != "" || (hasDispatch != nil && hasDispatch(rec.ID)))
}

// DispatchedAncestor walks parentId up the task tree (cycle-safe) to find the highest strict
// ancestor task with dispatchedAt != "" or hasDispatch(ancestorID). Never returns taskID itself.
func DispatchedAncestor(taskID string, tasks map[string]Record, hasDispatch func(string) bool) (string, bool) {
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

// IsDispatchedSubtask reports whether taskID is a strict descendant of a dispatched task.
func IsDispatchedSubtask(taskID string, tasks map[string]Record, hasDispatch func(string) bool) bool {
	_, ok := DispatchedAncestor(taskID, tasks, hasDispatch)
	return ok
}
