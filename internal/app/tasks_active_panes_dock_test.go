package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestTasksActivePanesDockCtrlWNavigationAndJump(t *testing.T) {
	u := newHub(t, 160, 42)
	u.task("t1", "First Task", "todo")
	u.task("t2", "Second Task", "in_progress")
	u.mux.add("p-run", "Worker Alpha", "t2", "running")
	u.add("turn", "tr-1", map[string]any{
		"taskId":   "t2",
		"paneId":   "p-run",
		"prompt":   "Refactor the active dock layout",
		"response": "In progress",
		"status":   "running",
	})

	// Dock is visible by default on Tasks page with pane name and last prompt summary.
	screen := u.screen()
	if !strings.Contains(screen, "Active Panes (1)") || !strings.Contains(screen, "Worker Alpha") || !strings.Contains(screen, "Refactor the active dock layout") {
		t.Fatalf("expected Active Panes dock on Tasks screen:\n%s", screen)
	}

	// Pressing ctrl+w shows the WIN prefix badge in the bottom bar.
	u.press("ctrl+w")
	if bar := u.screen(); !strings.Contains(bar, "WIN ctrl+w") {
		t.Fatalf("expected WIN ctrl+w badge in bottom bar:\n%s", bar)
	}

	// Finishing ctrl+w j focuses the Active Panes dock on pane:p-run.
	u.press("j")
	if ref := u.focused(); ref.Kind != "pane" || ref.ID != "p-run" {
		t.Fatalf("after ctrl+w j focused = %s, want pane:p-run", ref)
	}

	// Pressing ctrl+w k leaves the dock back to t1 in the outliner.
	u.press("ctrl+w", "k")
	if ref := u.focused(); ref.Kind != "task" || ref.ID != "t1" {
		t.Fatalf("after ctrl+w k focused = %s, want task:t1", ref)
	}

	// ctrl+w j -> enter jumps straight to Second Task (t2) + Hub Thread tab focused on tr-1!
	u.press("ctrl+w", "j", "enter")
	f := u.a.tasksFacts()
	if f.Extra["hubFocus"] != "true" || f.Extra["threads"] != "true" || f.Extra["task"] != "t2" {
		t.Fatalf("enter in dock should jump to task t2 + Thread tab, got extra=%+v", f.Extra)
	}
	if ref := u.focused(); ref.Kind != "turn" || ref.ID != "tr-1" {
		t.Fatalf("enter in dock focused = %s, want turn:tr-1", ref)
	}

	// ctrl+w j -> v jumps straight to live pane p-run on Panes in live terminal mode.
	u.press("ctrl+w", "j", "v")
	if u.a.ui.page != pageByPane || u.a.ui.majorMode != "terminal" || u.a.ui.activeTermPaneID != "p-run" {
		t.Fatalf("v in dock got page=%s mode=%s activePane=%q, want by_pane/terminal/p-run", u.a.ui.page, u.a.ui.majorMode, u.a.ui.activeTermPaneID)
	}

	// Detach, return to Tasks, and toggle dock off with g h d.
	u.a.runAction("pane.detach", nil)
	u.a.ui.page = pageTasks
	u.press("g", "h", "d")
	if hidden := u.screen(); strings.Contains(hidden, "Active Panes (1)") {
		t.Fatalf("g h d should hide Active Panes dock:\n%s", hidden)
	}
	// g h d again restores it.
	u.press("g", "h", "d")
	if shown := u.screen(); !strings.Contains(shown, "Active Panes (1)") {
		t.Fatalf("second g h d should restore Active Panes dock:\n%s", shown)
	}
}

// The cursor of the dock knows which panes are in view, with one line for each pane and with two.
func TestTasksDockViewportIsWhatIsDrawn(t *testing.T) {
	for _, slot := range []string{"below", "strip"} {
		t.Run(slot, func(t *testing.T) {
			u := newHub(t, 160, 42)
			u.inSubagentSlot(slot)
			u.task("t1", "First Task", "todo")
			for i := range 9 {
				u.mux.add(fmt.Sprintf("p-%d", i), fmt.Sprintf("Worker %d", i), "t1", "running")
			}
			u.screen()
			u.press("ctrl+w", "j")
			drawn := strings.Count(u.screen(), "(awaiting prompt…)") // only the dock says it
			cur := u.a.tasksFacts().Cursor
			if got := cur.ViewBottom - cur.ViewTop + 1; !cur.HasViewport || drawn == 0 || got != drawn {
				t.Errorf("the cursor has %d panes in view, %d are drawn:\n%s", got, drawn, u.screen())
			}
		})
	}
}
