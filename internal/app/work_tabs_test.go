package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestWorkTabsAndTheirSetting(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("repo", "repo-1", map[string]any{"title": "shop", "path": "/nowhere/shop", "defaultBranch": "main"})
	u.add("worktree", "wt-1", map[string]any{"title": "shop a", "path": "/nowhere/a", "branch": "feat/a", "repoId": "repo-1", "status": "active", "workDone": true})
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.add("lane", "lane-1", map[string]any{"title": "New cart", "laneStatus": "running", "paneId": "pane-a", "worktreeId": "wt-1"})
	on := func(want pageID, text string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for !strings.Contains(u.screen(), text) || !u.a.ui.onPage(want) {
			if time.Now().After(deadline) {
				t.Fatalf("on %q, want %q with %q:\n%s", u.a.ui.currentPage(), want, text, u.screen())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// The tabs are in the lines above the list. The news below can name the pages too.
	top := func() string { return strings.Join(strings.Split(u.screen(), "\n")[:4], "\n") }
	u.set("setting", domain.WhatsNewOwnPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	menu := func() []string {
		u.a.refreshCacheIfNeeded()
		u.press("g", "j")
		defer u.press("esc", "esc") // leaves the filter, then the picker
		var out []string
		for _, it := range u.choices() {
			if slices.ContainsFunc(workTabs, func(tab workTab) bool { return it.ID == "page:"+string(tab.id) }) {
				out = append(out, it.ID)
			}
		}
		return out
	}

	u.press("g", "u")
	on(pageCoordination, "New cart")
	for _, step := range []struct {
		key  string
		page pageID
		text string
	}{{")", pageQueues, "There is no queue yet"}, {")", pageDirty, "could not be read"}, {")", pageWorktrees, "◇ waiting"}, {")", pageRepos, "└ "}, {")", pageWhatsNew, "New and broken"}, {")", pageCoordination, "New cart"}, {"(", pageWhatsNew, "New and broken"}, {"(", pageRepos, "└ "}, {"(", pageWorktrees, "NOT MERGED"}} {
		u.press(step.key)
		on(step.page, step.text)
		if !strings.Contains(top(), "Coordination") || !strings.Contains(top(), "Worktrees") || !strings.Contains(top(), "Repos") {
			t.Errorf("%s has no tab line:\n%s", step.page, u.screen())
		}
	}
	u.wantFocused("worktree", "wt-1")
	if got := menu(); len(got) != len(workTabs) {
		t.Errorf("the page picker has %v", got)
	}

	// What's new is a page of its own: no tabs above it, and the last tab of Work is Repos.
	u.set("setting", domain.WhatsNewOwnPageSetting, "value", true)
	u.a.refreshCacheIfNeeded()
	if got := menu(); len(got) != len(workTabs) {
		t.Errorf("the page picker has %v with What's new as a page", got)
	}
	u.press("g", "u", "(")
	on(pageRepos, "└ ")
	u.a.openWhatsNew()
	on(pageWhatsNew, "New and broken")
	if strings.Contains(top(), "Worktrees") {
		t.Errorf("What's new still has the tabs of Work:\n%s", u.screen())
	}
	u.a.navBack()
	on(pageRepos, "└ ")

	// Without Coordination the page starts with Worktrees.
	u.set("setting", domain.CoordinationPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("g", "u")
	on(pageWorktrees, "◇ waiting")
	u.set("setting", domain.CoordinationPageSetting, "value", true)

	// So does Queues with its own.
	u.set("setting", "ui.queues_page", "value", false)
	u.a.refreshCacheIfNeeded()
	if got := menu(); slices.Contains(got, "page:queues") || strings.Contains(u.screen(), "Queues") {
		t.Errorf("Queues is off and still shown: %v\n%s", got, u.screen())
	}
	u.set("setting", "ui.queues_page", "value", true)

	// What's new leaves the tabs with its own setting.
	u.set("setting", domain.WhatsNewPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if got := menu(); slices.Contains(got, "page:whatsnew") || strings.Contains(u.screen(), "What's new") {
		t.Errorf("What's new is off and still shown: %v\n%s", got, u.screen())
	}
	u.set("setting", domain.WhatsNewPageSetting, "value", true)

	// Off: Coordination alone, and the tab keys do nothing.
	u.set("setting", domain.WorkPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("g", "u")
	on(pageCoordination, "New cart")
	u.press(")")
	on(pageCoordination, "New cart")
	if strings.Contains(u.screen(), "Worktrees") {
		t.Errorf("Work is off and shows tabs:\n%s", u.screen())
	}
	if got := menu(); !slices.Equal(got, []string{"page:coordination", "page:whatsnew"}) {
		t.Errorf("the page picker has %v while Work is off", got)
	}
	u.a.openWhatsNew()
	on(pageWhatsNew, "What's new")
	if strings.Contains(u.screen(), "Coordination   ") {
		t.Errorf("Work is off and What's new has tabs:\n%s", u.screen())
	}
	if !slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return strings.Contains(it.Label, "Coordination") }) {
		t.Error("the pins do not have Coordination while Work is off")
	}
}
