package tasks

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestShellTurnsAndPanesNeverTriggerNeedsOwnerOrUnreadAttention(t *testing.T) {
	s := newFakeSnap()
	s.records["task"] = []domain.Record{
		rec("task", "tk-shell", map[string]any{"title": "Shell Task", "status": "todo"}),
		rec("task", "tk-agent", map[string]any{"title": "Agent Task", "status": "todo"}),
	}
	s.records["pane"] = []domain.Record{
		rec("pane", "p-shell", map[string]any{"title": "Interactive Shell", "harness": "shell", "alive": true, "runStatus": "needs_input", "taskId": "tk-shell"}),
		rec("pane", "p-agent", map[string]any{"title": "Claude", "harness": "claude", "alive": true, "runStatus": "needs_input", "taskId": "tk-agent"}),
	}
	s.records["turn"] = []domain.Record{
		rec("turn", "tr-shell", map[string]any{"title": "tokei", "harness": "shell", "paneId": "p-shell", "taskId": "tk-shell", "response": "Total 252110", "unread": true}),
		rec("turn", "tr-agent", map[string]any{"title": "fix bug", "harness": "claude", "paneId": "p-agent", "taskId": "tk-agent", "response": "Fixed it.", "unread": true}),
	}

	var hub hubMemo
	idx := hub.of(s)
	views := taskViews(s.records["task"], idx, s, func(domain.Record) bool { return false })

	// Only tk-agent belongs in Needs You (views[2]); tk-shell must NOT appear there.
	if len(views[2]) != 1 || views[2][0].ID != "tk-agent" {
		t.Fatalf("Needs You tasks = %+v, want only tk-agent", views[2])
	}
	if hub.paneConv("p-shell").unread != 0 {
		t.Fatalf("shell pane unread count = %d, want 0", hub.paneConv("p-shell").unread)
	}
	if hub.paneConv("p-agent").unread != 1 {
		t.Fatalf("agent pane unread count = %d, want 1", hub.paneConv("p-agent").unread)
	}
}
