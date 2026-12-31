package app

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/agents"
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
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.PanesReplacesAgentsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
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
		a.ui.page = id
		f, _ := a.hostedFacts()
		leavesOnEsc := f.Extra["nestedNav"] == "true"
		a.HandleKeyForTest(keymap.Key{Name: "esc"})
		if a.ui.overlay != overlayNone || (!leavesOnEsc && a.ui.page != id) {
			t.Errorf("esc on %s opened %q on %s", id, a.ui.overlay, a.ui.page)
		}
		a.ui.overlay = overlayNone
	}
}

func TestExitedPaneRemoveVsDetachSetting(t *testing.T) {
	// 1. Default ui.pane_on_exit == "remove": auto-detach, close exited pane, focus next live pane.
	a, st, m := newFeedTestRig(t)
	m.add("p1", "First", "", "exited")
	m.add("p2", "Second", "", "idle")
	a.ui.page = pageAgents
	a.ui.majorMode = "terminal"
	a.ui.activeTermPaneID = "p1"

	var sink bytes.Buffer
	a.RenderFrame(&sink)

	if a.ui.majorMode != "normal" || a.ui.activeTermPaneID != "" {
		t.Fatalf("expected auto-detach on exited pane, got mode=%q active=%q", a.ui.majorMode, a.ui.activeTermPaneID)
	}
	if vis := a.visibleWorkspacePanes(); len(vis) != 1 || vis[0].ID != "p2" {
		t.Fatalf("expected exited pane p1 hidden from workspace under default ui.pane_on_exit=remove, got %+v", vis)
	}
	if rec, ok := a.focusedRecord(); !ok || rec.ID != "p2" {
		t.Fatalf("expected autofocus onto next live pane p2, got ok=%v id=%q", ok, rec.ID)
	}

	// 2. ui.pane_on_exit == "detach": auto-detach but keep exited pane visible in normal mode.
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.pane_on_exit"}, "value", "detach"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	m.add("p3", "Dead", "", "exited")
	a.tell(pageAgents, agents.Jump("p3"))
	a.ui.majorMode = "terminal"
	a.ui.activeTermPaneID = "p3"

	a.RenderFrame(&sink)

	if a.ui.majorMode != "normal" || a.ui.activeTermPaneID != "" {
		t.Fatalf("expected auto-detach under ui.pane_on_exit=detach, got mode=%q active=%q", a.ui.majorMode, a.ui.activeTermPaneID)
	}
	foundDead := false
	for _, p := range a.visibleWorkspacePanes() {
		if p.ID == "p3" {
			foundDead = true
		}
	}
	if !foundDead {
		t.Fatalf("expected exited pane p3 to stay visible under ui.pane_on_exit=detach")
	}
}

func TestEmptySlotEnterSpawnsAndAttachesNewTerminal(t *testing.T) {
	a, _, m := newFeedTestRig(t)
	a.ui.page = pageAgents
	a.SetSize(120, 32)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Pressing Enter on the empty workspace spawns a new shell terminal and attaches live!
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.List()) != 1 {
		t.Fatalf("expected 1 spawned terminal, got %d (%s)", len(m.List()), a.ui.statusMsg)
	}
	if a.ui.majorMode != "terminal" || a.ui.activeTermPaneID == "" {
		t.Fatalf("expected immediate live attach after Enter on empty slot, got mode=%q pane=%q", a.ui.majorMode, a.ui.activeTermPaneID)
	}
}

func TestProjectFilterKeepsPanesWithoutAProject(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	for _, id := range []string{"proj-mine", "proj-other"} {
		if _, err := st.Create(ctx, "project", id, map[string]any{"title": id}); err != nil {
			t.Fatal(err)
		}
	}
	for id, project := range map[string]string{"in-mine": "proj-mine", "in-other": "proj-other", "in-none": ""} {
		if _, err := st.Create(ctx, "task", id, map[string]any{"title": id, "projectId": project}); err != nil {
			t.Fatal(err)
		}
	}
	mine := domain.Ref{Kind: "project", ID: "proj-mine"}
	if _, err := st.Relate(ctx, domain.Ref{Kind: "task", ID: "in-mine"}, "in_project", mine, nil); err != nil {
		t.Fatal(err)
	}
	m.add("mine", "Mine", "in-mine", "idle")
	m.add("other", "Other", "in-other", "idle")
	m.add("free", "Free", "", "idle")
	m.add("free-task", "Free task", "in-none", "idle")
	a.runAction("ui.filter_project", map[string]any{"project": "proj-mine"})
	for keep, want := range map[bool][]string{true: {"free", "free-task", "mine"}, false: {"mine"}} {
		if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.project_filter_keep_unassigned"}, "value", keep); err != nil {
			t.Fatal(err)
		}
		a.refreshCacheIfNeeded()
		var got []string
		for _, p := range a.workspacePanes("") {
			got = append(got, p.ID)
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("keep unassigned %v: panes %v, want %v", keep, got, want)
		}
	}
}
