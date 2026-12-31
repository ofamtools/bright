package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
)

func newAttachHub(t *testing.T, nested bool) *hubUI {
	t.Helper()
	u := newHub(t, 160, 44)
	u.set("setting", domain.NestedPaneNavSetting, "value", nested)
	u.mux.add("pane-a", "Alpha", "", "running")
	u.mux.add("pane-b", "Beta", "", "running")
	u.a.refreshCacheIfNeeded()
	return u
}

func (u *hubUI) wantDetached(when string) {
	u.t.Helper()
	if u.a.ui.inTerminal() || u.a.ui.attachedPane() != "" {
		u.t.Fatalf("%s: mode %q, attached to %q", when, u.a.ui.majorMode, u.a.ui.attachedPane())
	}
}

func (u *hubUI) wantAttached(when, pane string) {
	u.t.Helper()
	if !u.a.ui.inTerminal() || u.a.ui.attachedPane() != pane || !u.a.isTerminalVisible(pane) {
		u.t.Fatalf("%s: mode %q, attached to %q, visible %v, status %q", when, u.a.ui.majorMode, u.a.ui.attachedPane(), u.a.isTerminalVisible(pane), u.a.ui.statusMsg)
	}
}

// Attaching never leaves the owner typing into a terminal that is not on the screen.
func TestAttachNeedsATerminalOnTheScreen(t *testing.T) {
	t.Run("a page without terminals opens the pane first", func(t *testing.T) {
		u := newAttachHub(t, true)
		u.a.switchPage(pageTasks)
		u.screen()
		if u.a.isTerminalVisible("pane-a") {
			t.Fatal("Tasks shows no terminal")
		}
		if err := u.a.runAction("pane.attach", map[string]any{"id": "pane-a"}); err != nil {
			t.Fatal(err)
		}
		if !u.a.ui.onPage(pageByPane) {
			t.Fatalf("attached on %q", u.a.ui.currentPage())
		}
		u.wantAttached("before the frame", "pane-a")
		u.screen()
		u.wantAttached("after the frame", "pane-a")
	})
	t.Run("without the drawer it is refused", func(t *testing.T) {
		u := newAttachHub(t, false)
		u.set("setting", domain.ByPaneTerminalDrawerSetting, "value", false)
		u.a.refreshCacheIfNeeded()
		for _, from := range []pageID{pageTasks, pageByPane} {
			u.a.switchPage(from)
			u.screen()
			if err := u.a.runAction("pane.attach", map[string]any{"id": "pane-a"}); err == nil {
				t.Errorf("on %s: no error", from)
			}
			u.wantDetached("pane.attach on " + string(from))
			u.a.attachLivePane("pane-a")
			u.wantDetached("attachLivePane on " + string(from))
			if !u.a.ui.onPage(from) || !strings.Contains(u.a.ui.statusMsg, "terminal is hidden") {
				t.Errorf("from %s to %s, it says %q", from, u.a.ui.currentPage(), u.a.ui.statusMsg)
			}
		}
	})
}

// What hides the terminal later gives the keys back to Mabuchii at the next frame.
func TestAHiddenTerminalDetaches(t *testing.T) {
	for name, tc := range map[string]struct {
		nested bool
		hide   func(u *hubUI)
	}{
		"other tab":     {true, func(u *hubUI) { u.a.tell(pageByPane, page.Command{Name: "stage_tab", N: 1}) }},
		"closed drawer": {false, func(u *hubUI) { u.a.tell(pageByPane, page.Command{Name: "toggle_drawer"}) }},
		"other pane":    {true, func(u *hubUI) { u.a.tell(pageByPane, agents.Jump("pane-b")) }},
		"other page":    {true, func(u *hubUI) { u.a.ui.standOn(pageTasks) }},
	} {
		t.Run(name, func(t *testing.T) {
			u := newAttachHub(t, tc.nested)
			if name == "other tab" {
				u.set("setting", domain.ByPaneSimplifyTabsSetting, "value", false)
				u.a.refreshCacheIfNeeded()
			}
			u.a.switchPage(pageByPane)
			u.a.attachLivePane("pane-a")
			u.screen()
			u.wantAttached("shown", "pane-a")
			tc.hide(u)
			u.screen()
			u.wantDetached("hidden")
		})
	}
}
