package app

import (
	"context"
	"testing"

	"bright/internal/keymap"
	"bright/internal/page/agents"
)

func TestSwitchWorkspaceKeyOpensThePicker(t *testing.T) {
	a, _, m := newFeedTestRig(t)
	m.add("p1", "One", "", "idle")
	a.ui.page = pageAgents
	a.HandleKeyForTest(keymap.Key{Name: "W", Rune: 'W'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("W opened %q, want the picker (%s)", a.ui.overlay, a.ui.statusMsg)
	}
}

func TestOpenPaneFromTurnFindsItInTheWorkspace(t *testing.T) {
	a, st, m := newFeedTestRig(t)
	m.add("other", "Other", "", "idle")
	m.add("mine-1", "Mine 1", "task-a", "idle")
	m.add("mine-2", "Mine 2", "task-a", "idle")
	turn, err := st.Create(context.Background(), "turn", "", map[string]any{"prompt": "x", "paneId": "mine-1"})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.tell(pageAgents, agents.Workspace("task-a"))
	a.openRecordShow(turn.Ref())
	a.runAction("turn.open_pane", nil)
	if rec, _ := a.focusedRecord(); a.ui.page != pageAgents || rec.ID != "mine-1" {
		t.Fatalf("on %s with %s, want mine-1 on agents (%s)", a.ui.page, rec.ID, a.ui.statusMsg)
	}
}

func TestWindowKeyOnTasksLeavesAgentsFocus(t *testing.T) {
	a, _, m := newFeedTestRig(t)
	m.add("p1", "One", "", "idle")
	a.tell(pageAgents, agents.Sidebar())
	a.ui.page = pageTasks
	for _, k := range []string{"ctrl+w", "w", "ctrl+w", "w"} { // to the hub and back
		a.HandleKeyForTest(keymap.Key{Name: k})
	}
	if a.ui.page = pageAgents; a.agentTerminalsFocused() {
		t.Fatal("ctrl+w w on Tasks moved the focus on Agents")
	}
}

func TestEscOpensNothingOnAnyPage(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	if _, err := st.Create(context.Background(), "schedule", "", map[string]any{"title": "Nightly"}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	for id := range a.hosted.pages {
		if a.hosted.keysFirst(id) {
			continue // Diff goes back on esc
		}
		a.ui.page = id
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		if a.ui.overlay != overlayNone || a.ui.page != id {
			t.Errorf("esc on %s opened %q on %s", id, a.ui.overlay, a.ui.page)
		}
		a.ui.overlay = overlayNone
	}
}
