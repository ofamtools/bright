package store

import "time"

// stampTaskCompletedAt keeps a task's completedAt in step with its status: set when the
// status becomes done, removed when it leaves done. Every task write passes here (Create and
// Patch), so the TUI, CLI, MCP and pipelines all stamp it. completedAt stays an ordinary
// property: a change that writes it keeps the value it wrote.
func stampTaskCompletedAt(wasDone bool, patch, props map[string]any, now time.Time) {
	if _, explicit := patch["completedAt"]; explicit {
		return
	}
	status, _ := props["status"].(string)
	switch isDone := status == "done"; {
	case isDone && !wasDone:
		props["completedAt"] = now.UTC().Format(time.RFC3339)
	case !isDone && wasDone:
		delete(props, "completedAt")
	}
}
