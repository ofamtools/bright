package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/sidetabs"
	"ofam.dev/mabuchii/internal/store"
)

type focusNavStubPage struct{}

func (focusNavStubPage) Facts(page.Snapshot) page.Facts  { return page.Facts{} }
func (focusNavStubPage) Draw(page.Canvas, page.Snapshot) {}
func (focusNavStubPage) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	if c, ok := in.(page.Column); ok && c.Step < 0 {
		return []page.Effect{page.FocusNav{}}
	}
	return nil
}

func TestMotionCrossingLeftEdgeEntersSideTabsAndRespectsOptOut(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.add("task", "t-1", map[string]any{"title": "Ship nav", "status": "todo"})
	u.press("g", "5") // Tasks page
	u.screen()

	if u.a.sideTabsFocused() {
		t.Fatal("sideTabs should not start focused")
	}

	// Default (ui.motion_cross_borders=true): h at left edge enters sideTabs.
	u.press("h")
	if !u.a.sideTabsFocused() {
		t.Fatal("h at left edge should focus sideTabs when ui.motion_cross_borders is enabled")
	}

	// h at Level 0 leftmost edge stays in sideTabs.
	u.press("h")
	if !u.a.sideTabsFocused() {
		t.Fatal("h inside sideTabs should keep focus in sideTabs")
	}

	// l inside sideTabs leaves sideTabs back into the open page.
	u.press("l")
	if u.a.sideTabsFocused() {
		t.Fatal("l inside sideTabs should leave sideTabs back into the open page")
	}

	// Opt-out (ui.motion_cross_borders=false): h stays in the page, l stays in sideTabs.
	u.set("setting", domain.MotionCrossBordersSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("h")
	if u.a.sideTabsFocused() {
		t.Fatal("h should not cross into sideTabs when ui.motion_cross_borders is false")
	}

	u.press("g", "\\")
	if !u.a.sideTabsFocused() {
		t.Fatal("g \\ should still focus sideTabs when ui.motion_cross_borders is false")
	}
	u.press("l")
	if !u.a.sideTabsFocused() {
		t.Fatal("l should not leave sideTabs when ui.motion_cross_borders is false")
	}
	u.press("esc")
	if u.a.sideTabsFocused() {
		t.Fatal("esc should still leave sideTabs")
	}
}

func TestFocusNavEffectFocusesSideTabs(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	if u.a.sideTabsFocused() {
		t.Fatal("sideTabs should not start focused")
	}

	u.a.do(focusNavStubPage{}, page.Column{Step: -1})
	if !u.a.sideTabsFocused() {
		t.Fatal("page.FocusNav effect did not focus sideTabs")
	}
}

func TestNestedPaneNavGeometryAndOverlay(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
	u.a.refreshCacheIfNeeded()

	// Non-nested page reserves normal sideTabs width.
	u.press("g", "1") // Focus
	u.screen()
	if u.a.nestedPaneNavActive() {
		t.Fatal("nestedPaneNavActive should be false on Focus page")
	}
	if w := u.a.sideTabsWidth(180); w <= 0 {
		t.Fatalf("sideTabsWidth on Focus = %d, want > 0", w)
	}
	if over := u.a.sideTabsOverWidth(180); over != 0 {
		t.Fatalf("sideTabsOverWidth on Focus = %d, want 0", over)
	}

	// Default (single-rail nested nav, ui.nested_pane_nav_dual_rail=false):
	// Level 1 pane rail owns column 0 when not focused in Level 0; focusing Level 0 swaps
	// the single left rail to Level 0 and hides the Level 1 rail (never two rails side-by-side).
	for _, tc := range []struct {
		name      string
		key       string
		want      pageID
		railTitle string
		focusKey  string
		focusVal  string
		optOut    bool
	}{
		{"Panes", "2", pageByPane, "Panes", "side", "panes", false},
		{"Agents", "4", pageAgents, "Live Panes", "nestedFocus", "nav", true},
	} {
		t.Run(tc.name+"/single_rail_default", func(t *testing.T) {
			u.set("setting", domain.PanesReplacesAgentsSetting, "value", !tc.optOut)
			u.a.refreshCacheIfNeeded()
			u.mux.add("p-nav-1", "Builder", "", "running")
			u.press("g", tc.key)
			scr := u.screen()
			if u.a.ui.currentPage() != tc.want {
				t.Fatalf("g %s opened %q, want %q", tc.key, u.a.ui.currentPage(), tc.want)
			}
			if !u.a.nestedPaneNavActive() || !u.a.nestedPaneNavSingleRail() {
				t.Fatalf("single-rail nested nav should be active on %s", tc.name)
			}
			if w := u.a.sideTabsWidth(180); w != 0 {
				t.Fatalf("single-rail Level 1 sideTabsWidth on %s = %d, want 0", tc.name, w)
			}
			if u.a.hideNestedPaneRail() {
				t.Fatalf("Level 1 rail should be visible when sideTabs is not focused on %s", tc.name)
			}
			if !strings.Contains(scr, tc.railTitle) {
				t.Fatalf("%s missing Level 1 rail title %q:\n%s", tc.name, tc.railTitle, scr)
			}

			// Focusing Level 0 swaps the single rail to main pages and hides Level 1 rail.
			u.a.focusSideTabs()
			scrL0 := u.screen()
			if w := u.a.sideTabsWidth(180); w <= 0 {
				t.Fatalf("Level 0 focused sideTabsWidth on %s = %d, want > 0", tc.name, w)
			}
			if !u.a.hideNestedPaneRail() {
				t.Fatalf("Level 1 rail must be hidden while Level 0 owns the single rail on %s", tc.name)
			}
			if strings.Contains(scrL0, "‹ Pages") {
				t.Fatalf("two rails drawn side-by-side on %s while Level 0 is focused:\n%s", tc.name, scrL0)
			}

			// l drills back into Level 1 pane list rail (not main content stage).
			u.press("l")
			u.screen()
			if u.a.sideTabsFocused() {
				t.Fatalf("l should leave Level 0 into Level 1 pane rail on %s", tc.name)
			}
			if w := u.a.sideTabsWidth(180); w != 0 {
				t.Fatalf("after l into Level 1, sideTabsWidth on %s = %d, want 0", tc.name, w)
			}
			if f, _ := u.a.hostedFacts(); f.Extra[tc.focusKey] != tc.focusVal {
				t.Fatalf("l on %s should land in Level 1 rail (%s=%q), got %+v", tc.name, tc.focusKey, tc.focusVal, f.Extra)
			}
		})
	}

	// Opt-in (ui.nested_pane_nav_dual_rail=true): keep main left nav open side-by-side.
	u.set("setting", domain.NestedPaneNavDualRailSetting, "value", true)
	u.a.refreshCacheIfNeeded()
	for _, tc := range []struct {
		name   string
		key    string
		want   pageID
		optOut bool
	}{
		{"Panes", "2", pageByPane, false},
		{"Agents", "4", pageAgents, true},
	} {
		t.Run(tc.name+"/dual_rail_opt_in", func(t *testing.T) {
			u.set("setting", domain.PanesReplacesAgentsSetting, "value", !tc.optOut)
			u.a.refreshCacheIfNeeded()
			u.press("g", tc.key)
			u.screen()
			if !u.a.nestedPaneNavActive() {
				t.Fatalf("nestedPaneNavActive should be true on %s", tc.name)
			}
			if w := u.a.sideTabsWidth(180); w <= 0 {
				t.Fatalf("dual-rail sideTabsWidth on %s = %d, want > 0", tc.name, w)
			}
			if u.a.hideNestedPaneRail() {
				t.Fatalf("dual-rail must not hide Level 1 rail on %s", tc.name)
			}
		})
	}

	// Opt-out restores normal sideTabs width.
	u.set("setting", domain.NestedPaneNavSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("g", "2")
	u.screen()
	if u.a.nestedPaneNavActive() {
		t.Fatal("nestedPaneNavActive should be false when ui.nested_pane_nav is false")
	}
	if w := u.a.sideTabsWidth(180); w <= 0 {
		t.Fatalf("opt-out sideTabsWidth = %d, want > 0", w)
	}
}

func TestSideTabsPreviewDoesNotClearUnreadUntilSelect(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.make("Audit", "Plan")
	u.add("decision", "dec-1", map[string]any{"title": "Pick one?", "status": "open", "choices": []any{"A", "B"}})
	u.press("g", "5") // Tasks
	u.screen()

	if !u.get("page", "audit").BoolProp("unread") {
		t.Fatal("Audit page should start unread")
	}
	if !domain.IsNewDecision(u.get("decision", "dec-1")) {
		t.Fatal("dec-1 should start unseen/new")
	}

	// Traverse Level 0 nav onto Decisions and Audit -> previews show in main area, unread stays intact.
	u.press("g", "\\")
	targets := u.a.ui.sideTargets(u.a.sideRows())
	moveTo := func(target string) {
		t.Helper()
		for range len(targets) + 2 {
			if u.a.sideTabs.Row() == target {
				return
			}
			u.press("j")
			u.screen()
		}
		t.Fatalf("could not move to %q in %v", target, targets)
	}

	moveTo(string(pageQuestions))
	if u.a.ui.currentPage() != pageQuestions {
		t.Fatalf("moving onto Decisions did not preview it, page=%q", u.a.ui.currentPage())
	}
	if !u.a.sideTabsFocused() {
		t.Fatal("previewing Decisions should keep focus in sideTabs")
	}
	if !domain.IsNewDecision(u.get("decision", "dec-1")) {
		t.Fatal("previewing Decisions in nav must NOT mark new decision as seen")
	}

	moveTo("page:audit")
	if u.a.ui.currentPage() != pageCustom || u.a.openPageID() != "audit" {
		t.Fatalf("moving onto Audit did not preview it, page=%q id=%q", u.a.ui.currentPage(), u.a.openPageID())
	}
	if !u.a.sideTabsFocused() {
		t.Fatal("previewing Audit should keep focus in sideTabs")
	}
	if !u.get("page", "audit").BoolProp("unread") {
		t.Fatal("previewing Audit in nav must NOT clear unread status")
	}

	// Esc cancels preview, restores Tasks, and leaves Audit unread.
	u.press("esc")
	u.screen()
	if u.a.sideTabsFocused() || u.a.ui.currentPage() != pageTasks {
		t.Fatalf("esc should cancel preview back to Tasks, focused=%v page=%q", u.a.sideTabsFocused(), u.a.ui.currentPage())
	}
	if !u.get("page", "audit").BoolProp("unread") {
		t.Fatal("canceling preview with esc must keep Audit unread")
	}

	// Selecting Audit with l commits selection and switches unread -> read.
	u.press("g", "\\")
	moveTo("page:audit")
	if !u.get("page", "audit").BoolProp("unread") {
		t.Fatal("Audit must remain unread before pressing l")
	}
	u.press("l")
	u.screen()
	if u.a.sideTabsFocused() || u.a.ui.currentPage() != pageCustom || u.a.openPageID() != "audit" {
		t.Fatalf("l should select Audit into main content, focused=%v page=%q id=%q", u.a.sideTabsFocused(), u.a.ui.currentPage(), u.a.openPageID())
	}
	if u.get("page", "audit").BoolProp("unread") {
		t.Fatal("selecting Audit with l must switch unread status to read")
	}
	// Plan was never selected so it must remain unread.
	if !u.get("page", "plan").BoolProp("unread") {
		t.Fatal("unselected Plan page must stay unread")
	}
}

func TestSingleRailNestedNavDrillsIntoPanesOnL(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.mux.add("p-1", "Alpha", "", "running")
	u.mux.add("p-2", "Beta", "", "idle")
	u.press("g", "5") // Start on Tasks
	u.screen()

	for _, tc := range []struct {
		name     string
		target   string
		wantPage pageID
		railKey  string
		railVal  string
		stageVal string
		optOut   bool
	}{
		{"Panes", string(pageByPane), pageByPane, "side", "panes", "content", false},
		{"Agents", string(pageAgents), pageAgents, "nestedFocus", "nav", "stage", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u.set("setting", domain.PanesReplacesAgentsSetting, "value", !tc.optOut)
			u.a.refreshCacheIfNeeded()
			tasksKey := "4"
			if tc.optOut {
				tasksKey = "5"
			}
			u.press("g", tasksKey)
			u.screen()
			u.press("h") // Enter Level 0 rail from Tasks
			if !u.a.sideTabsFocused() {
				t.Fatal("h from Tasks should enter Level 0 rail")
			}
			// Navigate to By pane / Agents in Level 0 (preview only, single rail).
			for range 20 {
				if u.a.sideTabs.Row() == tc.target {
					break
				}
				u.press("k")
				u.screen()
			}
			if u.a.sideTabs.Row() != tc.target {
				t.Fatalf("did not land on %q, got %q", tc.target, u.a.sideTabs.Row())
			}
			if u.a.ui.currentPage() != tc.wantPage {
				t.Fatalf("traversing onto %s did not preview it, got %q", tc.name, u.a.ui.currentPage())
			}
			if !u.a.hideNestedPaneRail() {
				t.Fatalf("previewing %s in Level 0 must hide Level 1 rail (only one rail)", tc.name)
			}

			// l on By pane / Agents drills single rail into Level 1 pane list (NOT stage).
			u.press("l")
			u.screen()
			if u.a.sideTabsFocused() {
				t.Fatalf("l on %s should leave Level 0 into Level 1 rail", tc.name)
			}
			if f, _ := u.a.hostedFacts(); f.Extra[tc.railKey] != tc.railVal {
				t.Fatalf("l on %s should focus Level 1 rail (%s=%q), got %+v", tc.name, tc.railKey, tc.railVal, f.Extra)
			}

			// Second l inside Level 1 enters main content stage.
			u.press("l")
			u.screen()
			if f, _ := u.a.hostedFacts(); f.Extra[tc.railKey] != tc.stageVal {
				t.Fatalf("l inside %s Level 1 rail should enter stage (%s=%q), got %+v", tc.name, tc.railKey, tc.stageVal, f.Extra)
			}

			// h returns stage -> Level 1 rail -> Level 0 rail.
			u.press("h")
			u.screen()
			if f, _ := u.a.hostedFacts(); f.Extra[tc.railKey] != tc.railVal || u.a.sideTabsFocused() {
				t.Fatalf("first h from %s stage should return to Level 1 rail, focusedL0=%v facts=%+v", tc.name, u.a.sideTabsFocused(), f.Extra)
			}
			u.press("h")
			u.screen()
			if !u.a.sideTabsFocused() {
				t.Fatalf("second h from %s Level 1 rail should return to Level 0 rail", tc.name)
			}
		})
	}
}

func TestOpenSpawnDialogDoesNotPresetParentID(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", store.SettingPromptLaunchPicker, "value", false)
	u.add("project", "proj-1", map[string]any{"title": "Bright"})
	u.add("task", "t-1", map[string]any{"title": "Build nav", "status": "in_progress", "projectId": "proj-1"})
	u.mux.add("pane-a", "Alpha", "t-1", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "taskId": "t-1", "prompt": "Hi", "response": "Done"})
	u.a.refreshCacheIfNeeded()

	fieldValue := func(name string) string {
		t.Helper()
		fp, ok := u.a.hosted.topForm(overlayForm)
		if !ok {
			t.Fatal("expected pane.spawn form to be open")
		}
		for _, f := range fp.Fields() {
			if f.Name == name {
				return domain.FormatValue(f.Value)
			}
		}
		return ""
	}

	// The pane itself is in focus on By pane while the page has its own list of panes.
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	// Focused on pane-a on By pane: inherits taskId & projectId, NOT parentId.
	u.press("g", "2")
	u.screen()
	u.wantFocused("pane", "pane-a")
	u.a.openSpawnDialog()
	if got := fieldValue("parentId"); got != "" {
		t.Fatalf("pane focus: openSpawnDialog preset parentId=%q, want empty", got)
	}
	if got := fieldValue("taskId"); got != "t-1" {
		t.Fatalf("pane focus: openSpawnDialog taskId=%q, want t-1", got)
	}
	if got := fieldValue("projectId"); got != "proj-1" {
		t.Fatalf("pane focus: openSpawnDialog projectId=%q, want proj-1", got)
	}
	u.press("esc")

	// Focused on turn-1: inherits taskId, NOT parentId.
	u.press("enter")
	u.screen()
	u.wantFocused("turn", "turn-1")
	u.a.openSpawnDialog()
	if got := fieldValue("parentId"); got != "" {
		t.Fatalf("turn focus: openSpawnDialog preset parentId=%q, want empty", got)
	}
	if got := fieldValue("taskId"); got != "t-1" {
		t.Fatalf("turn focus: openSpawnDialog taskId=%q, want t-1", got)
	}
}

// h and l that still move something in the page must not cross into the next region.
func TestMotionInsideThePageDoesNotCross(t *testing.T) {
	t.Run("caret of the Feed composer", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 40)
		u.a.ui.page = pageFeed
		u.screen()
		u.press("i")
		u.text("abc")
		u.press("esc")
		caret := func() int { f, _ := u.a.hostedFacts(); return f.Caret }
		if caret() == 0 {
			t.Fatal("the caret should stand behind the text")
		}
		for caret() > 0 {
			before := caret()
			u.press("h")
			if u.a.sideTabsFocused() || caret() >= before {
				t.Fatalf("h at caret %d went to %d, sideTabs focused: %t", before, caret(), u.a.sideTabsFocused())
			}
		}
		u.press("h")
		if !u.a.sideTabsFocused() {
			t.Fatal("h at the start of the text should cross into sideTabs")
		}
	})
	t.Run("linked records of a record page", func(t *testing.T) {
		u := newSideTabsUI(t, 180, 40)
		u.add("task", "t-1", map[string]any{"title": "Ship nav", "status": "todo"})
		for _, id := range []string{"d-1", "d-2", "d-3"} {
			u.add("document", id, map[string]any{"title": id, "taskId": "t-1"})
		}
		u.a.refreshCacheIfNeeded()
		u.a.openRecordShow(domain.Ref{Kind: "task", ID: "t-1"})
		u.screen()
		u.press("k", "enter") // to the strip, and into it
		u.screen()
		at := u.a.dots.FocusIndex()
		if at != 0 {
			t.Fatalf("enter should be on the first linked record, got %d:\n%s", at, u.screen())
		}
		for _, step := range []struct {
			key  string
			want int
		}{{"l", 1}, {"h", 0}} {
			u.press(step.key)
			if got := u.a.dots.FocusIndex(); got != step.want || u.a.sideTabsFocused() {
				t.Fatalf("%s went to linked record %d, want %d; sideTabs focused: %t", step.key, got, step.want, u.a.sideTabsFocused())
			}
		}
	})
}

// The pages rail only borrows the place of the pane rail: whatever is previewed from it, Agents
// keeps its focus, also in a window in which the pane rail has no room beside it.
func TestAgentsKeepsItsFocusWhileThePagesRailIsOpen(t *testing.T) {
	for _, width := range []int{180, 118} {
		for name, keys := range map[string][]string{
			"esc at once":           {"h", "esc"},
			"focus key at once":     {"h", "g", "\\"},
			"window key at once":    {"h", "ctrl+w", "l"},
			"esc after a preview":   {"h", "j", "esc"},
			"esc after a way about": {"h", "j", "k", "k", "esc"},
		} {
			t.Run(name, func(t *testing.T) {
				u := newSideTabsUI(t, width, 40)
				u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
				u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
				u.a.refreshCacheIfNeeded()
				u.a.keepSideTabs(1, domain.SideTabsOpen)
				u.a.keepSideTabs(sidetabs.Width, "40")
				u.mux.add("p-1", "Alpha", "", "running")
				u.mux.add("p-2", "Beta", "", "running")
				u.press("g", "4")
				u.screen()
				u.a.tell(pageAgents, page.Command{Name: "nested_nav_focus"})
				u.press("j")
				u.screen()
				before := u.a.agentsFacts()
				if before.Extra["nestedFocus"] != "nav" {
					t.Fatalf("w=%d: the pane rail has no focus at first: %+v", width, before.Extra)
				}
				for _, key := range keys {
					u.press(key)
					u.screen()
				}
				after := u.a.agentsFacts()
				if u.a.sideTabsFocused() || u.a.ui.currentPage() != pageAgents || after.Extra["nestedFocus"] != "nav" || after.Extra["pane"] != before.Extra["pane"] {
					t.Fatalf("w=%d: on %s with %+v, want the pane rail of Agents with pane %q", width, u.a.ui.currentPage(), after.Extra, before.Extra["pane"])
				}
			})
		}
	}
}

func TestAPreviewedPageNeverEntersTheHistory(t *testing.T) {
	for name, open := range map[string]func(*pageTabsUI){
		"the previewed row": func(u *pageTabsUI) { u.a.openSideTab(u.a.sideTabs.Row()) },
		"another page":      func(u *pageTabsUI) { u.a.openSideTab("page:plan") },
		"a built-in page":   func(u *pageTabsUI) { u.a.openSideTab(string(pageData)) },
		"a task":            func(u *pageTabsUI) { u.a.openSideTab(taskTarget + "t-1") },
		"a key of a page":   func(u *pageTabsUI) { u.a.switchPage(pageData) },
	} {
		t.Run(name, func(t *testing.T) {
			u := newSideTabsUI(t, 180, 40)
			u.make("Audit", "Plan")
			u.add("task", "t-1", map[string]any{"title": "Ship nav", "status": "todo"})
			u.press("g", "5")
			u.screen()
			steps := u.a.trail.at
			u.a.focusSideTabs()
			u.a.sideTabs.GoTo("page:audit")
			u.a.previewSideTab("page:audit")
			if u.a.openPageID() != "audit" {
				t.Fatal("Audit is not previewed")
			}
			open(u)
			if got := u.a.trail.at - steps; got != 1 || u.a.trail.places[steps].page != pageTasks {
				t.Fatalf("%d new steps in the history, want one, to Tasks: %+v", got, u.a.trail.places)
			}
		})
	}
}
