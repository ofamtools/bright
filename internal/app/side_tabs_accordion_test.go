package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestUnifiedLeftRailCtrlWLKeepsNavVisibleAndReturnsWithCtrlWH(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.add("task", "t-1", map[string]any{"title": "Unified rail", "status": "todo"})
	u.mux.add("p-1", "Alpha", "t-1", "running")
	u.mux.add("p-2", "Beta", "t-1", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "p-1", "taskId": "t-1", "prompt": "Hi", "response": "Done"})
	u.a.refreshCacheIfNeeded()

	for _, tc := range []struct {
		name   string
		page   pageID
		optOut bool
	}{
		{"Focus", pageFocus, false},
		{"Panes", pageByPane, false},
		{"Agents", pageAgents, true},
		{"Tasks", pageTasks, false},
		{"Pipelines", pagePipelines, false},
		{"Data", pageData, false},
		{"Config", pageConfig, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u.set("setting", domain.PanesReplacesAgentsSetting, "value", !tc.optOut)
			u.a.refreshCacheIfNeeded()
			u.a.switchPage(tc.page)
			u.screen()

			if !u.a.unifiedSideNavActive() {
				t.Fatal("unifiedSideNavActive should be true by default")
			}
			if w := u.a.sideTabsWidth(180); w <= 0 {
				t.Fatalf("sideTabsWidth on %s = %d, want > 0", tc.name, w)
			}

			// Enter left rail via g \ then move right into main stage with ctrl+w l.
			u.press("g", "\\")
			u.screen()
			if !u.a.sideTabsFocused() {
				t.Fatalf("g \\ should focus unified left rail on %s", tc.name)
			}
			u.press("ctrl+w", "l")
			scr := u.screen()
			if u.a.sideTabsFocused() {
				t.Fatalf("ctrl+w l should leave left rail into main stage on %s", tc.name)
			}
			if w := u.a.sideTabsWidth(180); w <= 0 {
				t.Fatalf("ctrl+w l hid left rail on %s (sideTabsWidth=%d)", tc.name, w)
			}
			if !strings.Contains(u.side(22), "PAGES") {
				t.Fatalf("ctrl+w l left rail missing PAGES header on %s:\n%s", tc.name, scr)
			}
			if u.a.inputMode() != "normal" {
				t.Fatalf("ctrl+w l switched major mode to %q on %s", u.a.inputMode(), tc.name)
			}
			switch tc.page {
			case pageByPane:
				if f, _ := u.a.hostedFacts(); f.Extra["side"] == "panes" {
					t.Fatalf("ctrl+w l left By pane stuck on hidden panes rail: %+v", f.Extra)
				}
			case pageAgents:
				if f, _ := u.a.hostedFacts(); f.Extra["nestedFocus"] != "stage" {
					t.Fatalf("ctrl+w l on Agents should focus stage, got %+v", f.Extra)
				}
			case pageData:
				if f, _ := u.a.hostedFacts(); f.Extra["focus"] != "table" {
					t.Fatalf("ctrl+w l on Data should focus table, got %+v", f.Extra)
				}
			}

			// ctrl+w h returns focus straight back into the unified left rail.
			u.press("ctrl+w", "h")
			u.screen()
			if !u.a.sideTabsFocused() {
				t.Fatalf("ctrl+w h from main stage should return to unified left rail on %s", tc.name)
			}
			if u.a.inputMode() != "normal" {
				t.Fatalf("ctrl+w h switched major mode to %q on %s", u.a.inputMode(), tc.name)
			}
			u.press("esc")
		})
	}
}

func TestUnifiedLeftRailPagesAccordionIsUserControlledNeverAutoCollapses(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.mux.add("p-1", "Alpha", "", "running")
	u.a.refreshCacheIfNeeded()

	// Expanded by default on every page — switching pages NEVER auto-collapses PAGES.
	for _, pid := range []pageID{pageTasks, pageByPane, pageAgents, pagePipelines, pageConfig, pageData, pageFocus} {
		u.a.switchPage(pid)
		side := u.side(22)
		if !u.a.pagesAccordionOpen() {
			t.Fatalf("PAGES accordion auto-collapsed when switching to %s", pid)
		}
		if !strings.Contains(side, "▾ PAGES") || !strings.Contains(side, "1 Focus") {
			t.Fatalf("expanded PAGES header or rows missing on %s:\n%s", pid, side)
		}
	}

	// User collapses PAGES via enter on accordion header.
	u.a.switchPage(pageByPane)
	u.screen()
	u.press("g", "\\")
	u.a.sideTabs.GoTo(pagesAccordionTarget)
	u.screen()
	u.press("enter")
	side := u.side(22)
	if u.a.pagesAccordionOpen() {
		t.Fatal("enter on ▾ PAGES should collapse accordion")
	}
	if !strings.Contains(side, "▸ PAGES") {
		t.Fatalf("collapsed rail should show ▸ PAGES:\n%s", side)
	}
	if strings.Contains(side, "1 Focus") {
		t.Fatalf("collapsed PAGES should hide page rows:\n%s", side)
	}
	if !strings.Contains(side, "Alpha") {
		t.Fatalf("active page SideNav (Alpha) should remain visible under collapsed ▸ PAGES:\n%s", side)
	}

	// Switching pages while collapsed preserves the user's collapsed state.
	u.press("esc")
	u.a.switchPage(pageAgents)
	u.screen()
	if u.a.pagesAccordionOpen() {
		t.Fatal("switching to Agents should preserve user-collapsed PAGES state")
	}
	u.a.switchPage(pageTasks)
	u.screen()
	if u.a.pagesAccordionOpen() {
		t.Fatal("switching to Tasks should preserve user-collapsed PAGES state")
	}

	// Space expands PAGES again; h collapses when open; l expands when closed; click toggles.
	u.press("g", "\\")
	if u.a.sideTabs.Row() != pagesAccordionTarget {
		t.Fatalf("g \\ with collapsed PAGES should focus accordion header, got %q", u.a.sideTabs.Row())
	}
	u.press("space")
	if !u.a.pagesAccordionOpen() {
		t.Fatal("space on ▸ PAGES should expand accordion")
	}
	u.press("h")
	if u.a.pagesAccordionOpen() {
		t.Fatal("h on ▾ PAGES should collapse accordion")
	}
	u.press("l")
	if !u.a.pagesAccordionOpen() {
		t.Fatal("l on ▸ PAGES should expand accordion")
	}
	u.press("esc")

	// Mouse click on PAGES accordion header toggles cleanly.
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, pagesAccordionTarget, -1))
	if u.a.pagesAccordionOpen() {
		t.Fatal("clicking ▾ PAGES should collapse accordion")
	}
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, pagesAccordionTarget, -1))
	if !u.a.pagesAccordionOpen() {
		t.Fatal("clicking ▸ PAGES should expand accordion")
	}
}

func TestUnifiedLeftRailActivePageSideNavProviders(t *testing.T) {
	t.Run("ByPane_and_Agents_single_rail", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 44)
		u.mux.add("p-1", "Alpha", "", "running")
		u.mux.add("p-2", "Beta", "", "idle")
		u.a.refreshCacheIfNeeded()

		for _, pid := range []pageID{pageByPane, pageAgents} {
			u.a.switchPage(pid)
			scr := u.screen()
			if !u.a.hideNestedPaneRail() {
				t.Fatalf("%s must hide duplicate nested rail when unified left rail is active", pid)
			}
			if strings.Contains(scr, "‹ Pages") {
				t.Fatalf("%s rendered duplicate second rail:\n%s", pid, scr)
			}
			nav := u.a.activeSideNav()
			if nav.Empty() {
				t.Fatalf("%s exposed empty SideNav", pid)
			}
			// Collapse PAGES so both pane rows are guaranteed visible in the rail, then click Beta.
			u.a.togglePagesAccordion()
			u.screen()
			clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("panes:p-2"), -1))
			u.screen()
			if f, _ := u.a.hostedFacts(); f.Focused.ID != "p-2" && f.Extra["pane"] != "p-2" {
				t.Fatalf("%s clicking Beta in unified rail did not select p-2: focused=%s extra=%+v", pid, f.Focused.ID, f.Extra)
			}
			u.a.togglePagesAccordion()
		}
	})

	t.Run("Work_and_Pipelines_tabs", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 44)
		u.a.switchPage(pagePipelines)
		u.a.togglePagesAccordion() // keep rail focused on PIPELINES section
		side := u.side(22)
		for _, want := range []string{"PIPELINES", "Pipelines", "Lanes", "Queues", "Helpers"} {
			if !strings.Contains(side, want) {
				t.Fatalf("Pipelines SideNav missing %q:\n%s", want, side)
			}
		}
		clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("pipe:lanes"), -1))
		if u.a.ui.currentPage() != pageLanes {
			t.Fatalf("clicking Lanes opened %q, want %q", u.a.ui.currentPage(), pageLanes)
		}
		u.screen()
		clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("pipe:queues"), -1))
		if u.a.ui.currentPage() != pageQueues {
			t.Fatalf("clicking Queues opened %q, want %q", u.a.ui.currentPage(), pageQueues)
		}
		// Now on Queues (a Work tab), WORK section lists Work tabs.
		u.screen()
		if !strings.Contains(u.side(22), "WORK") {
			t.Fatalf("Queues should show WORK section in unified rail:\n%s", u.side(22))
		}
		clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("work:repos"), -1))
		if u.a.ui.currentPage() != pageRepos {
			t.Fatalf("clicking Repos opened %q, want %q", u.a.ui.currentPage(), pageRepos)
		}
	})

	t.Run("Config_tabs_and_ten_categories", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 50)
		u.a.switchPage(pageConfig)
		u.a.togglePagesAccordion()
		side := u.side(24)
		for _, want := range []string{"CONFIG", "Bindings", "Settings", "SETTINGS", "Appearance"} {
			if !strings.Contains(side, want) {
				t.Fatalf("Config SideNav missing %q:\n%s", want, side)
			}
		}
		clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("tab:binding"), -1))
		u.screen()
		if f, _ := u.a.hostedFacts(); f.Extra["filterTargetKind"] != "binding" {
			t.Fatalf("clicking Bindings did not switch Config tab: %+v", f.Extra)
		}
		clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("cat:navigation"), -1))
		scr := u.screen()
		if f, _ := u.a.hostedFacts(); f.Extra["filterTargetKind"] != "setting" {
			t.Fatalf("clicking Navigation category did not switch to Settings: %+v", f.Extra)
		}
		if !strings.Contains(scr, "Navigation & Chrome") {
			t.Fatalf("Settings category badge missing after clicking Navigation category:\n%s", scr)
		}
	})

	t.Run("Data_Explorer_nouns_without_duplicate_sidebar", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 70)
		u.add("task", "t-1", map[string]any{"title": "Inspect data", "status": "todo"})
		u.a.switchPage(pageData)
		u.a.togglePagesAccordion()
		scr := u.screen()
		if strings.Contains(scr, "NOUNS  (h focus)") || strings.Contains(scr, "NOUNS · FOCUSED") {
			t.Fatalf("Data Explorer rendered duplicate inner NOUNS sidebar:\n%s", scr)
		}
		if !strings.Contains(u.side(22), "NOUNS") {
			t.Fatalf("Data Explorer unified rail missing NOUNS section:\n%s", u.side(22))
		}
		clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget("noun:task"), -1))
		u.screen()
		if f, _ := u.a.hostedFacts(); f.ModeFor != "task" || f.Extra["focus"] != "table" {
			t.Fatalf("clicking task noun in unified rail gave modeFor=%q extra=%+v", f.ModeFor, f.Extra)
		}
	})
}

func TestUnifiedLeftRailOptOutRestoresPriorBehavior(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.mux.add("p-1", "Alpha", "", "running")
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
	u.a.refreshCacheIfNeeded()

	if u.a.unifiedSideNavActive() {
		t.Fatal("unifiedSideNavActive should be false when ui.side_nav_pages_accordion is false")
	}

	u.a.switchPage(pageByPane)
	scr := u.screen()
	if w := u.a.sideTabsWidth(180); w != 0 {
		t.Fatalf("opt-out By pane sideTabsWidth = %d, want 0", w)
	}
	if !strings.Contains(scr, "Panes") {
		t.Fatalf("opt-out Panes should render its own nested rail:\n%s", scr)
	}

	u.a.switchPage(pageData)
	scrData := u.screen()
	if strings.Contains(u.side(22), "▾ PAGES") {
		t.Fatalf("opt-out should not draw PAGES accordion header:\n%s", u.side(22))
	}
	if !strings.Contains(scrData, "NOUNS") {
		t.Fatalf("opt-out Data Explorer should restore its inner NOUNS sidebar:\n%s", scrData)
	}
}

func TestUnifiedLeftRailMotionsNeverSwitchMajorMode(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	u.mux.add("p-1", "Alpha", "", "running")
	u.a.refreshCacheIfNeeded()

	for _, pid := range []pageID{pageByPane, pageAgents, pageConfig, pageData, pagePipelines, pageTasks} {
		u.a.switchPage(pid)
		u.screen()
		for _, seq := range [][]string{
			{"ctrl+w", "h"},
			{"j"},
			{"k"},
			{"h"},
			{"l"},
			{"ctrl+w", "l"},
			{"ctrl+w", "h"},
			{"esc"},
		} {
			u.press(seq...)
			if got := u.a.inputMode(); got != "normal" {
				t.Fatalf("on %s after %v: major mode switched to %q, want normal", pid, seq, got)
			}
		}
	}
}

func TestUnifiedLeftRailUnreadFinishedPanesSectionAndMarkRead(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	u.mux.add("p-done", "Worker A", "", "idle")
	u.mux.add("p-work", "Worker B", "", "running")
	u.add("turn", "tr-done", map[string]any{
		"paneId": "p-done", "prompt": "Ship it", "response": "Done.", "status": "done", "harness": "claude", "unread": true,
	})
	u.add("turn", "tr-work", map[string]any{
		"paneId": "p-work", "prompt": "Running", "status": "working", "harness": "claude", "unread": true,
	})
	u.a.refreshCacheIfNeeded()

	u.a.switchPage(pageByPane)
	u.a.togglePagesAccordion()
	side := u.side(22)
	if !strings.Contains(side, "UNREAD") || !strings.Contains(side, "Worker A") {
		t.Fatalf("sidebar missing UNREAD section for finished unread pane:\n%s", side)
	}
	nav := u.a.activeSideNav()
	if len(nav.Sections) == 0 || nav.Sections[0].Title != "UNREAD" || len(nav.Sections[0].Items) != 1 {
		t.Fatalf("expected UNREAD section at top with 1 item, got %+v", nav.Sections)
	}

	// Previewing must NOT clear unread status.
	u.a.activateSideNavItem(unreadPanePrefix+"p-done", true)
	if !u.get("turn", "tr-done").BoolProp("unread") {
		t.Fatal("previewing unread pane must not clear unread turn status")
	}

	// Selecting/clicking the unread pane opens it and marks finished turns read so it leaves UNREAD.
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideNavTarget(unreadPanePrefix+"p-done"), -1))
	u.screen()
	if u.get("turn", "tr-done").BoolProp("unread") {
		t.Fatal("selecting unread pane must mark finished turn read")
	}
	navAfter := u.a.activeSideNav()
	if len(navAfter.Sections) > 0 && navAfter.Sections[0].Title == "UNREAD" {
		t.Fatalf("UNREAD section should disappear once pane is read: %+v", navAfter.Sections)
	}

	// Opt-out via ui.sidebar_unread_panes=false hides the UNREAD section.
	u.set("turn", "tr-done", "unread", true)
	u.set("setting", "ui.sidebar_unread_panes", "value", false)
	u.a.refreshCacheIfNeeded()
	navOptOut := u.a.activeSideNav()
	if len(navOptOut.Sections) > 0 && navOptOut.Sections[0].Title == "UNREAD" {
		t.Fatalf("UNREAD section must be hidden when ui.sidebar_unread_panes is false: %+v", navOptOut.Sections)
	}
}

func TestSideRailRootMotions(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.press("g", "\\")
	u.a.sideTabs.GoTo(brandTarget)
	if actions := u.a.sideActions(); len(actions) != 0 {
		u.press("}")
		if got := u.a.sideTabs.Row(); got != sideActionTarget(actions[0].id) {
			t.Fatalf("from header reached %q, want first action", got)
		}
	}
	u.press("}")
	if got := u.a.sideTabs.Row(); got != pagesAccordionTarget {
		t.Fatalf("reached %q, want Pages", got)
	}
	u.press("}")
	if got, want := u.a.sideTabs.Row(), u.a.sideRows()[0].target; got != want {
		t.Fatalf("from Pages reached %q, want %q", got, want)
	}
	u.press("{")
	if got := u.a.sideTabs.Row(); got != pagesAccordionTarget || !u.a.sideTabsFocused() {
		t.Fatalf("backward reached %q, want Pages with rail still focused", got)
	}
}

func TestSideGroupStartsFollowSelectableHeadsAndSections(t *testing.T) {
	rows := []sideRow{{target: "main"}, {head: true, target: "open"}, {target: "first"}, {target: "second"}, {head: true, target: "closed", closed: true}}
	nav := page.SideNav{Sections: []page.SideNavSection{
		{Items: []page.SideNavItem{{ID: "a"}, {ID: "b"}}}, {}, {Items: []page.SideNavItem{{ID: "c"}}},
	}}
	starts := sideGroupStarts([]string{"main", "first", "second", "closed", sideNavTarget("a"), sideNavTarget("b"), sideNavTarget("c")}, rows, nav)
	if !starts["main"] || !starts["first"] || starts["second"] || !starts["closed"] || !starts[sideNavTarget("a")] || starts[sideNavTarget("b")] || !starts[sideNavTarget("c")] {
		t.Fatalf("unexpected group starts %v", starts)
	}
	starts = sideGroupStarts([]string{"main", "open", "first", "second", "closed"}, rows, page.SideNav{})
	if !starts["open"] || starts["first"] {
		t.Fatalf("selectable head should own the group: %v", starts)
	}
}

func TestReturningToRailFocusesCurrentPageWithUnreadTurns(t *testing.T) {
	for _, pid := range []pageID{pageByPane, pageAgents, pageReleases, pageFocus} {
		t.Run(string(pid), func(t *testing.T) {
			u := newSideTabsUI(t, 180, 44)
			if pid == pageAgents {
				u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
			}
			u.mux.add("p-done", "Worker", "", "idle")
			u.add("turn", "tr-done", map[string]any{
				"paneId": "p-done", "prompt": "Ship it", "response": "Done.", "status": "done", "harness": "claude", "unread": true,
			})
			u.a.refreshCacheIfNeeded()
			u.a.switchPage(pid)
			u.screen()
			if pid == pageFocus {
				nav := u.a.activeSideNav()
				if len(nav.Sections) != 1 || nav.Sections[0].ID != "unread" || len(nav.Sections[0].Items) == 0 {
					t.Fatalf("expected only UNREAD in the page nav, got %+v", nav.Sections)
				}
			}
			want := u.a.currentSideRow(u.a.pageRows())
			if want == "" || !u.a.pagesAccordionOpen() || u.a.ui.currentPage() != pid {
				t.Fatalf("expected %s in expanded PAGES, got page %s, row %q", pid, u.a.ui.currentPage(), want)
			}
			if pid == pageByPane {
				u.press("h")
			} else {
				u.press("ctrl+w", "h")
			}
			if !u.a.sideTabsFocused() || u.a.sideTabs.Row() != want {
				t.Fatalf("return to rail selected %q, want %q", u.a.sideTabs.Row(), want)
			}

			u.press("esc")
			u.a.togglePagesAccordion()
			u.press("ctrl+w", "h")
			if !u.a.sideTabsFocused() || u.a.sideTabs.Row() != pagesAccordionTarget || u.a.pagesAccordionOpen() {
				t.Fatalf("return to collapsed PAGES selected %q, want its header", u.a.sideTabs.Row())
			}
			if !u.get("turn", "tr-done").BoolProp("unread") {
				t.Fatal("entering the rail marked the turn read")
			}
		})
	}
}

func TestJumpUnreadCyclesWithoutReadingFromStageAndRail(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	for _, id := range []string{"alpha", "beta"} {
		u.mux.add(id, id, "", "idle")
		u.add("turn", "tr-"+id, map[string]any{
			"paneId": id, "prompt": "Ship it", "response": "Done.", "status": "done", "harness": "claude", "unread": true,
		})
	}
	u.a.refreshCacheIfNeeded()
	u.a.switchPage(pageByPane)
	u.screen()
	nav := u.a.activeSideNav()
	if len(nav.Sections) == 0 || nav.Sections[0].ID != "unread" || len(nav.Sections[0].Items) != 2 {
		t.Fatalf("expected two unread panes, got %+v", nav.Sections)
	}
	for _, i := range []int{0, 1, 0} {
		u.press("g", "]")
		want := sideNavTarget(nav.Sections[0].Items[i].ID)
		if !u.a.sideTabsFocused() || u.a.sideTabs.Row() != want {
			t.Fatalf("jump selected %q, want %q", u.a.sideTabs.Row(), want)
		}
	}
	for _, id := range []string{"alpha", "beta"} {
		if !u.get("turn", "tr-"+id).BoolProp("unread") {
			t.Fatalf("preview marked %s read", id)
		}
	}
}

func TestJumpUnreadFallsBackToAgentPages(t *testing.T) {
	u := newSideTabsUI(t, 180, 44)
	res, handled, err := u.a.handleUIAction("ui.nav.jump_unread", nil)
	if !handled || err != nil || res.Message != "No unread items in nav" || u.a.sideTabsFocused() {
		t.Fatalf("empty jump: handled=%t, message=%q, err=%v", handled, res.Message, err)
	}
	u.make("Audit")
	u.screen()
	u.press("g", "]")
	if !u.a.sideTabsFocused() || u.a.sideTabs.Row() != "page:audit" {
		t.Fatalf("jump selected %q, want unread Audit page", u.a.sideTabs.Row())
	}
}
