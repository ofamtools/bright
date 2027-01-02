package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func unifiedRailUI(t *testing.T) *pageTabsUI {
	t.Helper()
	u := newSideTabsUI(t, 180, 60)
	u.add("task", "t-1", map[string]any{"title": "Rail", "status": "todo"})
	u.mux.add("p-1", "Alpha", "t-1", "running")
	u.mux.add("p-2", "Beta", "t-1", "idle")
	u.a.refreshCacheIfNeeded()
	return u
}

// The stage shows the focus while it has the keys, and not while the left rail has them.
func TestUnifiedLeftRailLightsTheStageOnlyWhileItHasTheKeys(t *testing.T) {
	u := unifiedRailUI(t)
	stageLit := func() bool {
		for _, line := range strings.Split(u.screen(), "\n") {
			if cells := []rune(line); len(cells) > 40 && strings.Contains(string(cells[40:]), "▌") {
				return true
			}
			if cells := []rune(line); len(cells) > 24 && strings.Contains(string(cells[22:40]), "▌") {
				return true
			}
		}
		return false
	}
	for _, pid := range []pageID{pageAgents, pageByPane} {
		u.a.switchPage(pid)
		if !stageLit() {
			t.Errorf("%s: the stage has the keys and does not show it:\n%s", pid, u.screen())
		}
		u.press("ctrl+w", "h")
		if !u.a.sideTabsFocused() || stageLit() {
			t.Errorf("%s: the stage looks focused while the left rail has the keys:\n%s", pid, u.screen())
		}
		u.press("ctrl+w", "l")
		if u.a.sideTabsFocused() || !stageLit() {
			t.Errorf("%s: ctrl+w l must light the stage again:\n%s", pid, u.screen())
		}
	}
}

// Stepping from a previewed page into the active page's nav rows keeps focus in the rail.
func TestUnifiedLeftRailStepsFromAPreviewIntoThePageRows(t *testing.T) {
	for _, pid := range []pageID{pageByPane, pageAgents, pageConfig, pageData} {
		u := unifiedRailUI(t)
		u.set("setting", domain.SideNavActiveFirstSetting, "value", false)
		if pid == pageAgents {
			u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
		}
		u.a.refreshCacheIfNeeded()
		u.a.switchPage(pid)
		u.screen()
		u.press("g", "\\")
		rows := u.a.unifiedSideTargets(u.a.sideRows())
		last := ""
		for _, row := range rows {
			if strings.HasPrefix(row, sideNavItemPrefix) {
				break
			}
			last = row
		}
		for range rows {
			if u.a.sideTabs.Row() == last {
				break
			}
			u.press("j")
			u.screen()
		}
		if u.a.sideTabs.Row() != last || u.a.ui.currentPage() == pid {
			t.Fatalf("%s: j did not reach the last page: on %q, page %s", pid, u.a.sideTabs.Row(), u.a.ui.currentPage())
		}
		u.press("j")
		u.screen()
		if !u.a.sideTabsFocused() || !strings.HasPrefix(u.a.sideTabs.Row(), sideNavItemPrefix) || u.a.ui.currentPage() != pid {
			t.Fatalf("%s: j into its rows gave focus=%t row=%q page=%s", pid, u.a.sideTabsFocused(), u.a.sideTabs.Row(), u.a.ui.currentPage())
		}
		u.press("j")
		if !u.a.sideTabsFocused() {
			t.Fatalf("%s: the second j left the rail", pid)
		}
	}
}

func TestUnifiedLeftRailActiveFirstPutsPanesAbovePagesWithOptOut(t *testing.T) {
	u := unifiedRailUI(t)
	u.a.switchPage(pageByPane)
	side := u.side(24)
	alphaIdx := strings.Index(side, "Alpha")
	pagesIdx := strings.Index(side, "▾ PAGES")
	if alphaIdx < 0 || pagesIdx < 0 || alphaIdx > pagesIdx {
		t.Fatalf("expected active Panes nav (Alpha=%d) above ▾ PAGES (%d) by default:\n%s", alphaIdx, pagesIdx, side)
	}

	// Opt-out ui.side_nav_active_first=false puts PAGES above the active page's SideNav.
	u.set("setting", domain.SideNavActiveFirstSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	sideOff := u.side(24)
	alphaOff := strings.Index(sideOff, "Alpha")
	pagesOff := strings.Index(sideOff, "▾ PAGES")
	if pagesOff < 0 || alphaOff < 0 || pagesOff > alphaOff {
		t.Fatalf("opt-out ui.side_nav_active_first=false should render ▾ PAGES (%d) above Alpha (%d):\n%s", pagesOff, alphaOff, sideOff)
	}
}

// The setting says on which pages: a long list, such as the nouns of Data, leaves PAGES in sight.
func TestUnifiedLeftRailActiveFirstFollowsThePagesOfItsSetting(t *testing.T) {
	u := unifiedRailUI(t)
	u.a.switchPage(pageData)
	if side := u.side(24); !strings.Contains(side, "▾ PAGES") || strings.Index(side, "▾ PAGES") > strings.Index(side, "NOUNS") {
		t.Fatalf("Data is not in the list, so PAGES are first:\n%s", side)
	}
	u.set("setting", domain.SideNavActiveFirstSetting, "pages", []any{"data"})
	u.a.refreshCacheIfNeeded()
	if side := u.side(24); !strings.Contains(side, "NOUNS") || strings.Contains(side, "▾ PAGES") {
		t.Fatalf("Data is in the list, so its nouns are first:\n%s", side)
	}
}

func TestUnifiedLeftRailCtrlWLOnPagesHeadDropsThePreview(t *testing.T) {
	u := unifiedRailUI(t)
	u.a.switchPage(pageTasks)
	u.screen()
	u.press("g", "\\")
	u.press("k")
	if u.a.ui.currentPage() == pageTasks {
		t.Fatal("k in the list did not preview another page")
	}
	for range 20 {
		if u.a.sideTabs.Row() == pagesAccordionTarget {
			break
		}
		u.press("k")
	}
	if u.a.sideTabs.Row() != pagesAccordionTarget {
		t.Fatalf("k did not reach the head of PAGES: %q", u.a.sideTabs.Row())
	}
	u.press("ctrl+w", "l")
	if u.a.sideTabsFocused() || u.a.ui.currentPage() != pageTasks {
		t.Fatalf("ctrl+w l on PAGES left page %s, focus in rail %t", u.a.ui.currentPage(), u.a.sideTabsFocused())
	}
}

// By pane never stands on its own list of panes while the left rail shows it.
func TestUnifiedLeftRailByPaneStartsOnTheStageAndHCrosses(t *testing.T) {
	side := func(u *pageTabsUI) string { f, _ := u.a.hostedFacts(); return f.Extra["side"] }
	for name, enter := range map[string]func(*pageTabsUI){
		"switch": func(u *pageTabsUI) { u.a.switchPage(pageByPane) },
		"row":    func(u *pageTabsUI) { u.a.openSideTab(string(pageByPane)) },
	} {
		u := unifiedRailUI(t)
		enter(u)
		u.screen()
		if got := side(u); got != "content" || u.a.sideTabsFocused() {
			t.Fatalf("%s: By pane starts on %q", name, got)
		}
		u.press("h")
		if !u.a.sideTabsFocused() || side(u) != "content" {
			t.Fatalf("%s: h at the left edge gave side=%q, focus in rail %t", name, side(u), u.a.sideTabsFocused())
		}
	}
}

func TestUnifiedLeftRailLOnOpenPagesKeepsThemOpen(t *testing.T) {
	u := unifiedRailUI(t)
	u.press("g", "\\")
	u.a.sideTabs.GoTo(pagesAccordionTarget)
	u.press("l")
	if !u.a.pagesAccordionOpen() {
		t.Fatal("l closed the open PAGES")
	}
	u.press("h")
	u.press("h")
	if u.a.pagesAccordionOpen() {
		t.Fatal("h opened the closed PAGES")
	}
}

// Tasks in the Done view lists the same rows whether or not the left rail has the keys.
func TestUnifiedLeftRailFocusKeepsTheTasksList(t *testing.T) {
	u := unifiedRailUI(t)
	u.set("setting", "ui.tasks_list", "value", "tree")
	u.add("task", "t-done", map[string]any{"title": "Finished thing", "status": "done"})
	u.a.refreshCacheIfNeeded()
	u.a.switchPage(pageTasks)
	u.screen()
	for range 8 {
		if s := u.screen(); strings.Contains(s, "[Done") {
			break
		}
		u.press("alt+v")
	}
	if s := u.screen(); !strings.Contains(s, "[Done") {
		t.Fatalf("alt+v did not reach the Done view:\n%s", s)
	}
	for _, inRail := range []bool{false, true} {
		if inRail {
			u.press("g", "\\")
		}
		if s := u.screen(); u.a.sideTabsFocused() != inRail || !strings.Contains(s, "✓ Finished thing") || strings.Contains(s, "◆ Rail") {
			t.Fatalf("keys in the rail: %t. The Done view must show the done task only:\n%s", inRail, s)
		}
	}
}

// Without a pane, By pane stays open: the pages of its hidden list lead nowhere.
func TestUnifiedLeftRailOpensByPaneWithoutPanes(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.a.openSideTab(string(pageByPane))
	u.screen()
	u.press("enter")
	u.press("l")
	if u.a.ui.currentPage() != pageByPane {
		t.Fatalf("By pane without panes went to %s", u.a.ui.currentPage())
	}
}
