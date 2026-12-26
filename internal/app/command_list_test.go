package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
)

func TestCommandListOrder(t *testing.T) {
	for _, keysFirst := range []bool{true, false} {
		a, st, _ := newFeedTestRig(t)
		if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.command_keys_first"}, "value", keysFirst); err != nil {
			t.Fatal(err)
		}
		a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
		for _, r := range "dot.prev" {
			a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
		}
		rows := frameRows(a)
		i := rowWith(rows, "Focus previous dot")
		if i < 0 {
			t.Fatalf("dot.prev is not listed:\n%s", strings.Join(rows, "\n"))
		}
		key, name, id := strings.Index(rows[i], "▌,"), strings.Index(rows[i], "Focus previous dot"), strings.Index(rows[i], "dot.prev")
		if got := key >= 0 && key < name && name < id; got != keysFirst {
			t.Errorf("keys first %v: %q", keysFirst, rows[i])
		}
	}
}

func actionIndex(items []catalog.ActionSpec, id string) int {
	return slices.IndexFunc(items, func(sp catalog.ActionSpec) bool { return sp.ID == id })
}

func TestContextualActionsOrderNounPageGlobal(t *testing.T) {
	h := newDotsUI(t)
	h.on(pageTasks, dotsOwner)
	h.press(";")

	items := h.a.overlayActionsList(h.a.currentFacts())
	iNoun := actionIndex(items, "task.cycle_status")
	iPage := actionIndex(items, "task.hub_compose")
	iGlobal := actionIndex(items, "record.set")
	if iNoun < 0 || iPage < 0 || iGlobal < 0 {
		t.Fatalf("missing expected actions: task.cycle_status=%d task.hub_compose=%d record.set=%d", iNoun, iPage, iGlobal)
	}
	if !(iNoun < iPage && iPage < iGlobal) {
		t.Fatalf("`;` must order this noun -> this page -> global; got noun=%d page=%d global=%d", iNoun, iPage, iGlobal)
	}
	for _, otherPage := range []string{"feed.expand_all", "ui.prototype.live", "view.use", "pane.switch_workspace"} {
		if idx := actionIndex(items, otherPage); idx >= 0 {
			t.Errorf("`;` on tasks page must not show other-page action %q (index %d)", otherPage, idx)
		}
	}
	if scr := h.screen(); !strings.Contains(scr, "THIS NOUN") {
		t.Errorf("`;` overlay must label the THIS NOUN group:\n%s", scr)
	}

	// Opt out of showing global actions in `;`.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_show_global"}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	noGlobal := h.a.overlayActionsList(h.a.currentFacts())
	if actionIndex(noGlobal, "task.cycle_status") < 0 || actionIndex(noGlobal, "task.hub_compose") < 0 {
		t.Fatalf("with ui.actions_show_global=false, this noun and this page actions must remain")
	}
	if idx := actionIndex(noGlobal, "record.set"); idx >= 0 {
		t.Errorf("with ui.actions_show_global=false, global action record.set must be omitted (got %d)", idx)
	}

	// Opt out of scope grouping in `;`: restores plain catalog order and drops scope labels.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_group_by_scope"}, "value", false); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	if scr := h.screen(); strings.Contains(scr, "THIS NOUN") {
		t.Errorf("with ui.actions_group_by_scope=false, scope gutter must be hidden:\n%s", scr)
	}
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_group_by_scope"}, "value", true); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()

	// Re-enable global and test focused dot: dot noun -> this page -> global.
	if _, err := h.st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.actions_show_global"}, "value", true); err != nil {
		t.Fatal(err)
	}
	h.a.reloadCache()
	h.press("esc", "esc")
	h.focusDot(dotsPR)
	h.press(";")
	dotItems := h.a.overlayActionsList(h.a.currentFacts())
	iDotNoun := actionIndex(dotItems, "pr.approve")
	iDotPage := actionIndex(dotItems, "task.hub_compose")
	iDotGlobal := actionIndex(dotItems, "record.set")
	if !(iDotNoun >= 0 && iDotNoun < iDotPage && iDotPage < iDotGlobal) {
		t.Fatalf("`;` on focused PR dot must order pr noun -> tasks page -> global; got pr=%d page=%d global=%d", iDotNoun, iDotPage, iDotGlobal)
	}
}

func TestContextualActionsOrderFocusedNounBeforeParentsThenPageThenGlobal(t *testing.T) {
	a, _, _ := newReplyRig(t, 140, 42)
	showAt(t, a, pageFeed, "turn-7")
	press(a, ";")

	items := a.overlayActionsList(a.currentFacts())
	iTurn := actionIndex(items, "turn.reply")
	iPane := actionIndex(items, "pane.send")
	iTask := actionIndex(items, "task.cycle_status")
	iPage := actionIndex(items, "feed.expand_all")
	iGlobal := actionIndex(items, "record.set")
	if !(iTurn >= 0 && iTurn < iPane && iPane < iTask && iTask < iPage && iPage < iGlobal) {
		t.Fatalf("`;` on a turn must order turn -> parent pane -> grandparent task -> feed page -> global; got turn=%d pane=%d task=%d page=%d global=%d",
			iTurn, iPane, iTask, iPage, iGlobal)
	}
	if idx := actionIndex(items, "task.hub_compose"); idx >= 0 {
		t.Errorf("`;` on feed page must not offer tasks-page action task.hub_compose (index %d)", idx)
	}
}
