package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

func TestLivePaneAutoReadAttachSettleInputDetachAndOptOut(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	pane := u.mux.add("p-live", "Live Chat", "t-1", "idle")
	u.mux.add("p-other", "Other Pane", "t-1", "idle")
	u.add("pane", "p-live", map[string]any{"title": "Live Chat", "harness": "claude", "runStatus": "idle", "unread": true})
	u.add("pane", "p-other", map[string]any{"title": "Other Pane", "harness": "claude", "runStatus": "idle", "unread": true})
	u.add("turn", "tr-done", map[string]any{
		"paneId": "p-live", "harness": "claude", "status": "done", "unread": true, "prompt": "Hi", "response": "Hello",
	})
	u.add("turn", "tr-running", map[string]any{
		"paneId": "p-live", "harness": "claude", "status": "running", "unread": true, "prompt": "Still thinking",
	})
	u.add("turn", "tr-other", map[string]any{
		"paneId": "p-other", "harness": "claude", "status": "done", "unread": true, "prompt": "Other", "response": "Done",
	})
	u.add("agent_task", "at-live", map[string]any{
		"title": "Fix live read", "paneId": "p-live", "unread": true, "agentStatus": "done",
	})
	u.add("summary_report", "sr-pane", map[string]any{
		"title": "Pane summary", "sourceKind": "pane", "sourceId": "p-live", "paneId": "p-live", "read": false,
	})
	u.add("summary_report", "sr-task", map[string]any{
		"title": "Task summary", "sourceKind": "task", "sourceId": "t-1", "paneId": "p-live", "read": false,
	})
	u.a.refreshCacheIfNeeded()

	// Previewing in the left rail MUST NOT clear unread status.
	u.a.activateSideNavItem(unreadPanePrefix+"p-live", true)
	if !u.get("turn", "tr-done").BoolProp("unread") || !u.get("agent_task", "at-live").BoolProp("unread") || u.get("summary_report", "sr-pane").BoolProp("read") {
		t.Fatal("left-rail preview must never mark pane items read")
	}

	// Attaching to the live pane clears finished turns, pane unread, pane agent_task, and pane summary_report,
	// while leaving running turns, other panes, and task-scoped summary_reports untouched.
	u.a.attachLivePane("p-live")
	if !u.a.ui.inTerminal() || u.a.ui.attachedPane() != "p-live" {
		t.Fatalf("expected live terminal attached on p-live, inTerm=%v attached=%q", u.a.ui.inTerminal(), u.a.ui.attachedPane())
	}
	if u.get("turn", "tr-done").BoolProp("unread") {
		t.Error("attaching live pane must mark finished turn read")
	}
	if u.get("pane", "p-live").BoolProp("unread") {
		t.Error("attaching live pane must clear pane unread")
	}
	if u.get("agent_task", "at-live").BoolProp("unread") {
		t.Error("attaching live pane must mark pane-scoped agent_task read")
	}
	if !u.get("summary_report", "sr-pane").BoolProp("read") || u.get("summary_report", "sr-pane").StringProp("readAt") == "" {
		t.Error("attaching live pane must mark pane-scoped summary_report read with readAt")
	}
	if !u.get("turn", "tr-running").BoolProp("unread") {
		t.Error("running turn must not be marked read before completion")
	}
	if !u.get("turn", "tr-other").BoolProp("unread") || !u.get("pane", "p-other").BoolProp("unread") {
		t.Error("other pane's unread records must remain untouched")
	}
	if u.get("summary_report", "sr-task").BoolProp("read") {
		t.Error("task-scoped summary_report must not be marked read by pane attach")
	}

	// Continuous live-session settle while attached: newly finished reply clears on next frame.
	u.set("turn", "tr-running", "status", "done")
	u.set("turn", "tr-running", "response", "Finished while attached")
	u.screen()
	if u.get("turn", "tr-running").BoolProp("unread") {
		t.Error("settleLivePaneRead must clear newly finished turn while attached to live pane")
	}

	// Typing & submitting in a live pane keeps the live-chat turn unread=false when enabled.
	for _, r := range "follow up" {
		u.a.trackLiveTerminalTurnInput(pane, keymap.Key{Name: string(r), Rune: r, Raw: []byte(string(r))})
	}
	u.a.trackLiveTerminalTurnInput(pane, keymap.Key{Name: "enter", Raw: []byte{'\r'}})
	u.a.refreshCacheIfNeeded()
	foundLiveTurn := false
	for _, tr := range u.a.search.findRecords("turn", "") {
		if tr.StringProp("prompt") == "follow up" {
			foundLiveTurn = true
			if tr.BoolProp("unread") {
				t.Error("live-pane typed turn should start unread=false when ui.live_pane_auto_read is enabled")
			}
		}
	}
	if !foundLiveTurn {
		t.Fatal("expected typed live-pane turn to be recorded")
	}

	// Detaching clears any reply that landed just before detach.
	u.add("turn", "tr-last", map[string]any{
		"paneId": "p-live", "harness": "claude", "status": "done", "unread": true, "prompt": "Final", "response": "Bye",
	})
	u.a.refreshCacheIfNeeded()
	u.a.detachLivePane()
	if u.a.ui.inTerminal() {
		t.Fatal("expected detached terminal after detachLivePane")
	}
	if u.get("turn", "tr-last").BoolProp("unread") {
		t.Error("detaching live pane must mark newly finished turn read")
	}

	// Opt-out (ui.live_pane_auto_read = false) skips auto-mark-read on attach, settle, input, and detach.
	u.set("setting", domain.LivePaneAutoReadSetting, "value", false)
	u.add("turn", "tr-optout", map[string]any{
		"paneId": "p-live", "harness": "claude", "status": "done", "unread": true, "prompt": "Opt out", "response": "Kept unread",
	})
	u.a.refreshCacheIfNeeded()
	u.a.attachLivePane("p-live")
	u.screen()
	for _, r := range "opt out msg" {
		u.a.trackLiveTerminalTurnInput(mux.PaneInfo{ID: "p-live", Harness: "claude", Alive: true}, keymap.Key{Name: string(r), Rune: r, Raw: []byte(string(r))})
	}
	u.a.trackLiveTerminalTurnInput(mux.PaneInfo{ID: "p-live", Harness: "claude", Alive: true}, keymap.Key{Name: "enter", Raw: []byte{'\r'}})
	u.a.detachLivePane()
	if !u.get("turn", "tr-optout").BoolProp("unread") {
		t.Error("ui.live_pane_auto_read=false must keep finished turn unread")
	}
	u.a.refreshCacheIfNeeded()
	for _, tr := range u.a.search.findRecords("turn", "") {
		if tr.StringProp("prompt") == "opt out msg" && !tr.BoolProp("unread") {
			t.Error("ui.live_pane_auto_read=false must keep typed live-pane turn unread=true")
		}
	}
}
