package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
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

func TestUITransitionsPageSwitchesAndCommandsWithoutDoubleLog(t *testing.T) {
	u := pagedHub(t, "thread")
	ctx := t.Context()

	// Start cleanly on dashboard with empty history.
	u.a.ui.standOn(pageDashboard)
	if _, err := u.a.store.ClearActionHistory(ctx); err != nil {
		t.Fatal(err)
	}

	// 1. Direct switchPage logs ui.page.switch with FromPage -> Page.
	u.a.switchPage(pageTasks)
	entries, err := u.a.store.ListActionHistory(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("after switchPage got %d rows (%+v), want 1", len(entries), entries)
	}
	if entries[0].ActionID != "ui.page.switch" || entries[0].FromPage != "dashboard" || entries[0].Page != "tasks" || entries[0].Surface != "tui" || entries[0].Origin != domain.MutationOriginUser {
		t.Fatalf("unexpected switchPage entry: %+v", entries[0])
	}

	// 2. clickTopBarTab logs ui.page.switch from tasks -> feed.
	u.a.clickTopBarTab(render.HitZone{Scope: "shell", Kind: "tab", ID: string(pageFeed), Sub: tabOfPage})
	entries, err = u.a.store.ListActionHistory(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("after clickTopBarTab got %d rows (%+v), want 2", len(entries), entries)
	}
	if entries[0].ActionID != "ui.page.switch" || entries[0].FromPage != "tasks" || entries[0].Page != "feed" {
		t.Fatalf("unexpected clickTopBarTab entry: %+v", entries[0])
	}

	// 3. Dispatched ui.page.goto logs ONE ui.page.goto entry with FromPage -> Page (no duplicate ui.page.switch).
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "data"}); err != nil {
		t.Fatal(err)
	}
	entries, err = u.a.store.ListActionHistory(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("after ui.page.goto got %d rows (%+v), want 3 (no double-log)", len(entries), entries)
	}
	if entries[0].ActionID != "ui.page.goto" || entries[0].FromPage != "feed" || entries[0].Page != "data" || entries[0].Origin != domain.MutationOriginUser {
		t.Fatalf("unexpected ui.page.goto entry: %+v", entries[0])
	}

	// 4. Pure cursor pageCommand ("down") is excluded, while substantive command ("filter") is logged.
	u.a.executeBoundAction(pageCommandAction, map[string]any{"command": "down"})
	entries, err = u.a.store.ListActionHistory(ctx, "", 10)
	if err != nil || len(entries) != 3 {
		t.Fatalf("cursor pageCommand should be excluded: got %d rows (%v)", len(entries), err)
	}

	u.a.switchPage(pageFocus)
	beforeCmd, _ := u.a.store.ListActionHistory(ctx, "", 20)
	u.a.executeBoundAction(pageCommandAction, map[string]any{"command": "filter"})
	afterCmd, err := u.a.store.ListActionHistory(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterCmd) != len(beforeCmd)+1 {
		t.Fatalf("substantive pageCommand got %d rows, want %d", len(afterCmd), len(beforeCmd)+1)
	}
	if afterCmd[0].ActionID != pageCommandAction || afterCmd[0].Page != "focus" || afterCmd[0].Origin != domain.MutationOriginUser || !strings.Contains(afterCmd[0].ArgsJSON, `"filter"`) {
		t.Fatalf("unexpected pageCommand entry: %+v", afterCmd[0])
	}

	// 5. Opt-out setting history.capture_ui_transitions=false suppresses UI transitions cleanly.
	if _, err := u.a.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: actionhistory.CaptureUITransitionsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	u.a.reloadCache()
	beforeOptOut := len(afterCmd)
	u.a.switchPage(pageTasks)
	afterOptOut, err := u.a.store.ListActionHistory(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterOptOut) != beforeOptOut {
		t.Fatalf("opt-out history.capture_ui_transitions=false still recorded row: %+v", afterOptOut[0])
	}
}
