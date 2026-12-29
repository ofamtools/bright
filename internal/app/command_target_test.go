package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// target chooses a command in the open list and returns what the list says about it.
func (h *uiHarness) target(id string) (domain.Ref, string) {
	h.t.Helper()
	sp, ok := h.a.catalog.Get(id)
	if !ok {
		h.t.Fatalf("no command %q", id)
	}
	return h.a.commandTarget(sp)
}

func TestCommandsActOnTheSelectionOrItsNearestParent(t *testing.T) {
	a, st, _ := newReplyRig(t, 140, 42)
	h := &uiHarness{t: t, a: a, st: st}
	showAt(t, a, pageFeed, "turn-7")
	press(a, ":")
	for id, want := range map[string]domain.Ref{
		"turn.toggle_star":  {Kind: "turn", ID: "turn-7"},
		"record.delete":     {Kind: "turn", ID: "turn-7"},
		"tag.set":           {Kind: "turn", ID: "turn-7"},
		"dot.list":          {Kind: "turn", ID: "turn-7"},
		"pane.send":         {Kind: "pane", ID: "pane-7"},
		"task.cycle_status": {Kind: "task", ID: "task-1"},
		"pane.pick":         {},
		"ui.page.next":      {},
	} {
		if got, _ := h.target(id); got != want {
			t.Errorf("%s says it acts on %v, want %v", id, got, want)
		}
	}
	if got, asks := h.target("pr.approve"); got.ID != "" || asks != "pr" {
		t.Errorf("pr.approve with no pull request: target %v, asks %q", got, asks)
	}
	press(a, "esc", "esc", ";")
	if !h.offers("task.cycle_status") || !h.offers("pane.send") || h.offers("pr.approve") {
		t.Error("`;` on a thread must offer its own, its pane's and its task's commands only")
	}
	h.text("task.cycle_status")
	row := rowWith(frameRows(a), "Acts on Ship replies")
	if row < 0 || !strings.Contains(frameRows(a)[row], "task") {
		t.Fatalf("the list does not name its target:\n%s", strings.Join(frameRows(a), "\n"))
	}
	before := h.get("task", "task-1").StringProp("status")
	pickFocused(a)
	if h.get("task", "task-1").StringProp("status") == before {
		t.Errorf("the thread's task did not change (status %q)", a.ui.statusMsg)
	}

	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.command_target"}, "value", false); err != nil {
		t.Fatal(err)
	}
	press(a, ":")
	h.text("task.cycle_status")
	if rowWith(frameRows(a), "Acts on") >= 0 {
		t.Error("ui.command_target off must leave the line out")
	}
}

func TestTagCommandOpensTheTagPickerForTheSelection(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press(":")
	h.chooseAction("tag.set")
	if scr := h.screen(); !strings.Contains(scr, "Tags for ") {
		t.Errorf("choosing tag.set must open the tag picker for the selected task:\n%s", scr)
	}
}

func TestExpandActsOnTheFocusedDot(t *testing.T) {
	h := newDotsUI(t)
	h.a.mux.SetStateChangeCallback(nil)
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "noun", ID: "pane"}, domain.ShowInDotBarProp, domain.DotBarLive); err != nil {
		t.Fatal(err)
	}
	pane := domain.Ref{Kind: "pane", ID: "dots-live"}
	mustCreate(t, h.st, "pane", pane.ID, map[string]any{"title": "Live linked pane", "taskId": dotsOwner.ID})
	if _, err := h.a.mux.Spawn(mux.SpawnOptions{ID: pane.ID, Title: "Live linked pane", TaskID: dotsOwner.ID, Command: "cat", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	h.on(pageTasks, dotsOwner)
	h.focusDot(pane)
	h.press(";")
	h.chooseAction("pane.toggle_expand")
	if h.a.ui.overlay != overlayCard || h.a.cardModalRef() != pane {
		t.Errorf("overlay %q shows %v, want the card of %v (status %q)", h.a.ui.overlay, h.a.cardModalRef(), pane, h.a.ui.statusMsg)
	}
}
