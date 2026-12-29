package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// What the window does itself, without the dispatcher, is done again by a replay too.
func TestReplayOfWhatTheWindowDoesItself(t *testing.T) {
	u := pagedHub(t, "links")
	latest := func(actionID string) domain.ActionHistoryEntry {
		t.Helper()
		entries, err := u.a.store.ListActionHistory(t.Context(), actionID, 1)
		if err != nil || len(entries) != 1 {
			t.Fatalf("%s is not in the history: %v, %v", actionID, entries, err)
		}
		return entries[0]
	}
	replay := func(id string) {
		t.Helper()
		if _, err := u.a.history().Replay(map[string]any{"id": id}, "picker"); err != nil {
			t.Fatal(err)
		}
	}

	u.a.executeBoundAction("task.hub_cycle_tab", map[string]any{"tab": "thread"})
	want, entry := u.tab(), latest("task.hub_cycle_tab")
	u.a.hubAction("task.hub_cycle_tab", map[string]any{"tab": "links"})
	if u.tab() == want {
		t.Fatalf("the tab stayed on %s", want)
	}
	replay(entry.ID)
	u.wantTab(want)
	if again := latest("task.hub_cycle_tab"); again.ID == entry.ID || again.Surface != "picker" {
		t.Errorf("the replay is not in the history: %+v", again)
	}

	u.a.executeBoundAction("record.show", map[string]any{"kind": "document", "id": "doc-01", "view": "mine"})
	entry = latest("record.show")
	u.a.openHostedPage(pageTasks, nil)
	replay(entry.ID)
	u.wantFocused("document", "doc-01")
	if f, ok := u.a.factsOf(pageShow); !u.a.ui.onPage(pageShow) || !ok || f.Extra["viewSource"] != "override" {
		t.Errorf("not on Show with its view: %+v", f.Extra)
	}
}

func TestRecentActionsOpenByKeyOnEveryPage(t *testing.T) {
	for _, id := range []pageID{pageTasks, pageAgents, pageFeed} {
		u := pagedHub(t, "thread")
		u.a.runAction("task.create", map[string]any{"title": "x"})
		u.a.switchPage(id)
		u.press("alt+r")
		if open, ok := u.a.over.activePickerPage(); !ok || open.Title() != "Recent Actions" {
			t.Errorf("alt+r on %s does not open Recent Actions", id)
		}
	}
}
