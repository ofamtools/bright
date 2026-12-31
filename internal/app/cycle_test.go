package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
)

// The keys after t go on and back on every page, each time for what that page has.
func TestTheTMenuCyclesOnEveryPage(t *testing.T) {
	fact := func(name string) func(*hubUI) string {
		return func(u *hubUI) string { f, _ := u.a.hostedFacts(); return f.Extra[name] }
	}
	onPage := func(u *hubUI) string { return string(u.a.ui.currentPage()) }
	for _, c := range []struct {
		name  string
		on    pageID
		key   string
		state func(*hubUI) string
	}{
		{"main pages", pageTasks, "t", onPage},
		{"the tabs of Work", pageCoordination, "s", onPage},
		{"the tabs of a task", pageTasks, "s", (*hubUI).tab},
		{"the tabs of a page", pageNoise, "s", fact("tab")},
		{"the views of a page", pageToday, "v", fact("todayView")},
		{"the views of the files", pageFiles, "v", fact("view")},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newHub(t, 200, 60)
			u.fullTask()
			u.selectTask("full")
			u.a.switchPage(c.on)
			before := c.state(u)
			u.press("t", c.key)
			if now := c.state(u); now == before {
				t.Fatalf("t %s stays at %q", c.key, now)
			}
			u.press("t", strings.ToUpper(c.key))
			if now := c.state(u); now != before {
				t.Fatalf("t %s goes back to %q, want %q", strings.ToUpper(c.key), now, before)
			}
		})
	}
	u := newHub(t, 200, 60)
	u.a.switchPage(pageFeed)
	for key, want := range map[string]string{"s": "This page has no subtabs", "v": "This page has no other view", "f": "No card has the focus here"} {
		if u.press("t", key); u.a.ui.statusMsg != want {
			t.Errorf("t %s says %q, want %q", key, u.a.ui.statusMsg, want)
		}
	}
}

// What t did by itself is on t and one more key now: a plain t would never be reached.
func TestNothingIsLeftOnAPlainT(t *testing.T) {
	u := newHub(t, 200, 60)
	keys := map[string]string{}
	for _, b := range u.a.keymap.AllBindings() {
		if b.Key == "t" && b.Mode != "picker" && b.Mode != "insert" {
			t.Errorf("%s is still on t", b.ID)
		}
		keys[b.ID] = b.Key
	}
	for id, want := range map[string]string{
		"spec.task.mark_today": "t d", "spec.feed.pick_target": "t p", "bind.feed.empty.pick_target": "t p",
		"spec.link.attach_task": "t a", "spec.slack.promote_task": "t a",
	} {
		if keys[id] != want {
			t.Errorf("%s is on %q, want %q", id, keys[id], want)
		}
	}
	for id, all := range u.a.hosted.keys {
		for _, k := range all {
			if k.Name == "t" && k.Mode == "normal" && k.When != "inside" && k.When != "waiting" {
				t.Errorf("the page %s still has t", id)
			}
		}
	}
	for id, command := range map[pageID]string{
		pageToday: "t d toggle", pageQuestions: "t k task", pageByPane: "t k task", pageWorktrees: "t k task",
		pageDirty: "t k task", pageCoordination: "t k task", pageTasks: "t g task.hub_cycle_tag",
		pageWhatsNew: "t y try", pageRelease: "t y try", pageSystem: "t r trim",
	} {
		name, does := command[:3], command[4:]
		found := false
		for _, k := range u.a.hosted.keys[id] {
			in, _ := k.Intent.(page.Command)
			found = found || k.Name == name && in.Name == does
		}
		if !found {
			mode := "minor.page." + string(id)
			for _, b := range u.a.keymap.AllBindings() {
				if b.Mode == mode && b.Key == name && b.Action == pageCommandAction && b.Args["command"] == does {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("%s has no %s", id, command)
		}
	}
}

// tab and backtab of a page are in minor.page.<id>, and the shell lets them through to there.
func TestPageBindingsRunTheCommandsOfThePage(t *testing.T) {
	u := newHub(t, 200, 60)
	u.a.switchPage(pageNoise)
	tab := func() string { f, _ := u.a.hostedFacts(); return f.Extra["tab"] }
	first := tab()
	if u.press("tab"); tab() == first {
		t.Fatalf("tab stays at %q", first)
	}
	if u.press("backtab"); tab() != first {
		t.Fatalf("backtab goes to %q, want %q", tab(), first)
	}
	if err := u.a.runAction(pageCommandAction, map[string]any{"page": "nowhere", "command": "tab"}); err == nil {
		t.Error("a page that is not there took a command")
	}
}

// The guards of the page bindings read Facts.Guards: without them W is dead on Data.
func TestPageBindingsSeeTheGuardsOfThePage(t *testing.T) {
	u := newHub(t, 200, 60)
	u.a.switchPage(pageData)
	u.a.tell(pageData, page.Command{Name: "table"})
	u.press("W")
	if f, _ := u.a.hostedFacts(); f.Extra["allCols"] != "true" {
		t.Fatalf("W does not show all columns: %v", f.Extra)
	}
}
