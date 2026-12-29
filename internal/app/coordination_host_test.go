package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestCoordinationPageAndItsSetting(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("repo", "repo-1", map[string]any{"title": "shop", "path": "/nowhere/shop", "defaultBranch": "main"})
	u.add("worktree", "wt-1", map[string]any{"title": "shop a", "path": "/nowhere/a", "branch": "feat/a", "repoId": "repo-1", "status": "active"})
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.add("lane", "lane-1", map[string]any{"title": "New cart", "laneStatus": "running", "paneId": "pane-a", "worktreeId": "wt-1"})

	// Without the Work page Coordination is a page of its own.
	u.set("setting", domain.WorkPageSetting, "value", false)
	inNavigation := func() (pins, picks bool) {
		u.a.refreshCacheIfNeeded()
		pins = slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "coordination" })
		u.press("g", "j")
		picks = slices.ContainsFunc(u.choices(), func(it picker.Item) bool { return it.ID == "page:coordination" })
		u.press("esc", "esc") // leaves the filter, then the picker
		return pins, picks
	}
	for _, on := range []bool{true, false} {
		u.set("setting", domain.CoordinationPageSetting, "value", on)
		if pins, picks := inNavigation(); pins != on || picks != on {
			t.Errorf("setting %v: in the pins %v, in the picker %v", on, pins, picks)
		}
	}

	// Its key opens it, whatever the setting says.
	u.press("g", "u")
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(u.screen(), "New cart") {
		if time.Now().After(deadline) {
			t.Fatalf("the lane never showed up:\n%s", u.screen())
		}
		time.Sleep(20 * time.Millisecond)
	}
	u.wantFocused("lane", "lane-1")
}
