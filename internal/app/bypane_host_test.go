package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/bypane"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/picker"
)

// cartHub has one pane with an exchange, two documents and an open decision.
func cartHub(t *testing.T) *hubUI {
	t.Helper()
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "prompt": "Make the cart.", "response": "The cart is made."})
	u.add("document", "doc-1", map[string]any{"title": "Cart notes", "paneId": "pane-a"})
	u.add("document", "doc-2", map[string]any{"title": "Cart plan", "paneId": "pane-a"})
	u.add("question", "ques-1", map[string]any{"title": "Ship it today?", "status": "open", "direction": "from_agent", "paneId": "pane-a"})
	return u
}

// By default a badge shows its records in the page: enter goes into them and opens no picker.
func TestByPaneBadgesShowTheirRecordsInThePage(t *testing.T) {
	u := cartHub(t)
	if err := u.a.runAction("ui.page.by_pane", nil); err != nil {
		t.Fatal(err)
	}
	if got := u.screen(); !strings.Contains(got, "DECISIONS") || !strings.Contains(got, "Ship it today?") {
		t.Fatalf("without topics the first badge shows its decision:\n%s", got)
	}
	// Up from the talk: past the decision to the badges, then to the documents and into them.
	u.press("l", "k", "k", "l", "enter")
	if got := u.screen(); u.a.ui.page != pageByPane || u.childOpen() || !strings.Contains(got, "DOCUMENTS") || !strings.Contains(got, "Cart notes") || !strings.Contains(got, "Cart plan") {
		t.Fatalf("l and enter show the two documents in the page: page %q, picker open %v\n%s", u.a.ui.page, u.childOpen(), got)
	}
	if f, _ := u.a.factsOf(pageByPane); f.Extra["stop"] != "docs" || f.Focused.Kind != "document" {
		t.Fatalf("enter goes to the first document: facts %v, focused %v", f.Extra, f.Focused.Ref())
	}
	u.press("k", "h", "enter", "enter")
	if u.a.ui.page != pageQuestions {
		t.Fatalf("enter on the decision opened %q:\n%s", u.a.ui.page, u.screen())
	}
	u.wantFocused("question", "ques-1")
}

// The setting takes the By pane page out of the page picker and the pins. Its command opens
// it either way, the hints name no key that the page takes, and with the inline badge section off
// enter on the questions badge lands on the Decisions page, on that decision.
func TestByPanePageItsSettingAndTheQuestionsBadge(t *testing.T) {
	u := cartHub(t)
	u.set("setting", sections.BadgeSectionSetting, "value", false)

	for _, on := range []bool{false, true} {
		u.set("setting", domain.ByPanePageSetting, "value", on)
		u.a.refreshCacheIfNeeded()
		pins := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "by_pane" })
		u.press("g", "j")
		picks := slices.ContainsFunc(u.choices(), func(it picker.Item) bool { return it.ID == "page:by_pane" })
		u.press("esc", "esc") // leaves the filter, then the picker
		if pins != on || picks != on {
			t.Errorf("setting %v: in the pins %v, in the picker %v", on, pins, picks)
		}
	}

	if err := u.a.runAction("ui.page.by_pane", nil); err != nil {
		t.Fatal(err)
	}
	if got := u.screen(); !strings.Contains(got, "NEEDS YOU") || !strings.Contains(got, "1 decision") || !strings.Contains(got, "The cart is made.") {
		t.Fatalf("the page shows the pane, its badge and the last exchange:\n%s", got)
	}
	u.wantFocused("pane", "pane-a")
	// The page takes enter, a and f itself, so no hint names what they do on other pages.
	if got := u.screen(); strings.Contains(got, "enter attach") || strings.Contains(got, "a attach") || strings.Contains(got, "cycle view") {
		t.Errorf("a hint names a key that does something else on this page:\n%s", got)
	}
	u.press("g", "j", "p", "a", "n", "e", "s")
	pickFocused(u.a)
	if got := u.screen(); u.a.ui.page != pageByPane || !strings.Contains(got, "Page -> Panes") {
		t.Errorf("the page picker opens the page and names it in the status line:\n%s", got)
	}
	// Up from the talk: past the rows of the two documents, to the badges.
	u.press("l", "k", "k", "k", "enter")
	if u.a.ui.page != pageQuestions {
		t.Fatalf("enter on the questions badge opened %q:\n%s", u.a.ui.page, u.screen())
	}
	u.wantFocused("question", "ques-1")
	u.press("ctrl+o", "l", "enter")
	if got := u.choices(); u.a.ui.page != pageByPane || len(got) != 2 || !strings.HasPrefix(got[0].ID, "document:doc-") {
		t.Fatalf("ctrl+o comes back, and l and enter list the pane's two documents: page %q, choices %v", u.a.ui.page, got)
	}
	u.press("esc", "esc", "esc")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["side"] != "panes" {
		t.Fatalf("esc returns to the panes: facts %v", f.Extra)
	}
}

func TestByPaneStandardPagePosition2AndLiveTerminalDrawer(t *testing.T) {
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "running")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "prompt": "Check", "response": "Ready."})

	// Standard page #2 opens with g 2 by default.
	u.press("g", "2")
	if u.a.ui.page != pageByPane {
		t.Fatalf("g 2 opened %q, want %q", u.a.ui.page, pageByPane)
	}

	// v opens the live terminal drawer right on By pane.
	u.press("v")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["drawer"] != "open" || f.Extra["side"] != "terminal" {
		t.Fatalf("v did not open/focus drawer: %+v", f.Extra)
	}
	if got := u.screen(); !strings.Contains(got, "TERMINAL · Alpha") {
		t.Fatalf("drawer header not visible:\n%s", got)
	}

	// enter inside drawer attaches live PTY in-place without leaving By pane.
	u.press("enter")
	if u.a.ui.page != pageByPane || u.a.ui.majorMode != "terminal" || u.a.ui.activeTermPaneID != "pane-a" {
		t.Fatalf("attach in drawer failed: page=%q mode=%q active=%q", u.a.ui.page, u.a.ui.majorMode, u.a.ui.activeTermPaneID)
	}

	// ctrl+a z zooms the By pane terminal drawer while staying attached.
	u.press("ctrl+a", "z")
	if f, _ := u.a.factsOf(pageByPane); u.a.ui.majorMode != "terminal" || f.Extra["drawerZoom"] != "true" {
		t.Fatalf("ctrl+a z failed: mode=%q facts=%+v", u.a.ui.majorMode, f.Extra)
	}

	// ctrl+a d detaches cleanly back to By pane with drawer still open & focused.
	u.press("ctrl+a", "d")
	if u.a.ui.page != pageByPane || u.a.ui.majorMode != "normal" || u.a.ui.activeTermPaneID != "" {
		t.Fatalf("ctrl+a d failed: page=%q mode=%q active=%q", u.a.ui.page, u.a.ui.majorMode, u.a.ui.activeTermPaneID)
	}
	if f, _ := u.a.factsOf(pageByPane); f.Extra["drawer"] != "open" || f.Extra["side"] != "terminal" {
		t.Fatalf("drawer state after detach: %+v", f.Extra)
	}

	// v closes the drawer cleanly.
	u.press("v")
	if f, _ := u.a.factsOf(pageByPane); f.Extra["drawer"] != "" || f.Extra["side"] == "terminal" {
		t.Fatalf("v did not close drawer: %+v", f.Extra)
	}

	// Opt-out ui.by_pane_standard_page=false returns g 2 to Feed.
	u.set("setting", domain.ByPaneStandardPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("g", "2")
	if u.a.ui.page != pageFeed {
		t.Fatalf("opt-out g 2 opened %q, want %q", u.a.ui.page, pageFeed)
	}
}

func TestCodeFilesExcludedFromArtifactAndDocumentListsWithOptOut(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("task", "task-1", map[string]any{"title": "Ship", "status": "in_progress"})
	u.mux.add("pane-a", "Alpha", "task-1", "idle")
	u.add("document", "doc-spec", map[string]any{"title": "design.md", "path": "docs/design.md", "format": "md", "taskId": "task-1", "paneId": "pane-a"})
	u.add(domain.CodeFileKind, "code-1", map[string]any{"title": "scroll.go", "path": "internal/app/scroll.go", "language": "go", "format": "go", "taskId": "task-1", "paneId": "pane-a"})
	u.add("document", "doc-legacy-go", map[string]any{"title": "legacy.go", "path": "internal/app/legacy.go", "format": "go", "taskId": "task-1", "paneId": "pane-a"})
	u.a.refreshCacheIfNeeded()

	// Default: only design.md appears in artifactsForPaneOrTask and By pane documents badge.
	arts := u.a.lib.artifactsForPaneOrTask("pane-a", "task-1")
	if len(arts) != 1 || arts[0].ID != "doc-spec" {
		t.Fatalf("default artifactsForPaneOrTask = %+v, want only doc-spec", arts)
	}
	u.press("g", "2")
	if got := u.screen(); !strings.Contains(got, "1 document") {
		t.Fatalf("By pane should show 1 document (excluding code files):\n%s", got)
	}

	// Opt-out ui.code_files_in_artifacts=true includes code files in artifacts/doc lists.
	u.set("setting", domain.CodeFileInArtifactsSetting, "value", true)
	u.a.refreshCacheIfNeeded()
	artsOpt := u.a.lib.artifactsForPaneOrTask("pane-a", "task-1")
	if len(artsOpt) != 3 {
		t.Fatalf("opt-out artifactsForPaneOrTask len = %d, want 3 (%+v)", len(artsOpt), artsOpt)
	}
}

func TestByPaneTurnCardExpandsWithSpace(t *testing.T) {
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "idle")
	u.add("turn", "turn-1", map[string]any{"paneId": "pane-a", "prompt": "Ship it", "response": "Done."})
	u.a.refreshCacheIfNeeded()

	u.press("g", "2")
	if u.a.ui.page != pageByPane {
		t.Fatalf("expected pageByPane, got %q", u.a.ui.page)
	}
	// Enter right-hand conversation (stopTalk focuses turn-1).
	u.press("enter")
	u.wantFocused("turn", "turn-1")

	// Space opens the 70x70 expanded Card modal for the focused turn.
	u.press("space")
	if u.a.ui.overlay != overlayCard || u.a.cardModalRef() != (domain.Ref{Kind: "turn", ID: "turn-1"}) {
		t.Fatalf("expected space on By pane turn to open overlayCard for turn-1, got overlay=%q ref=%s", u.a.ui.overlay, u.a.cardModalRef())
	}

	// Space again collapses the card modal back to By pane.
	u.press("space")
	if u.a.ui.overlay != overlayNone || u.a.ui.page != pageByPane {
		t.Fatalf("expected space to collapse card modal back to By pane, got overlay=%q page=%q", u.a.ui.overlay, u.a.ui.page)
	}
}

func TestByPaneStablePanesSectionAndOptOut(t *testing.T) {
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "running")
	u.mux.add("pane-b", "Beta", "", "idle")
	u.mux.add("pane-c", "Gamma", "", "idle")
	u.add("question", "ques-1", map[string]any{"title": "Ship now?", "status": "open", "direction": "from_agent", "paneId": "pane-c"})
	u.a.refreshCacheIfNeeded()

	u.press("g", "2")
	got := u.screen()
	for _, want := range []string{"NEEDS YOU", "WORKING", "PANES", "3 open"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q on By pane:\n%s", want, got)
		}
	}
	if strings.Contains(got, "IDLE") {
		t.Fatalf("default By pane should use PANES instead of IDLE:\n%s", got)
	}

	u2 := newHub(t, 132, 40)
	u2.mux.add("pane-a", "Alpha", "", "running")
	u2.mux.add("pane-b", "Beta", "", "idle")
	u2.set("setting", bypane.StablePanesSetting, "value", false)
	u2.a.refreshCacheIfNeeded()
	u2.press("g", "2")
	legacy := u2.screen()
	if !strings.Contains(legacy, "IDLE") || strings.Contains(legacy, "PANES") {
		t.Fatalf("opt-out should restore IDLE section:\n%s", legacy)
	}
}

func TestPanesReplacesAgentsAndOptOut(t *testing.T) {
	u := newHub(t, 132, 40)
	u.mux.add("pane-a", "Alpha", "", "running")
	u.a.refreshCacheIfNeeded()

	// By default (ui.always_show_agents_in_nav=true), BOTH Panes (g 2) and Agents (g 4) appear in standardMainPages.
	std := u.a.ui.standardMainPages()
	if len(std) != 9 || std[1].id != pageByPane || std[1].num != "2" || std[3].id != pageAgents || std[3].num != "4" {
		t.Fatalf("expected Panes at g 2 and Agents at g 4 in standardMainPages, got %+v", std)
	}
	u.press("g", "2")
	if u.a.ui.page != pageByPane {
		t.Fatalf("g 2 opened %q, want %q", u.a.ui.page, pageByPane)
	}
	if got := u.screen(); !strings.Contains(got, "Panes") {
		t.Fatalf("expected renamed 'Panes' title on screen:\n%s", got)
	}
	u.press("g", "4")
	if u.a.ui.page != pageAgents {
		t.Fatalf("g 4 opened %q, want %q", u.a.ui.page, pageAgents)
	}

	// Default: ui.page.goto("agents") opens pageAgents, while "panes"/"by_pane" open pageByPane.
	u.a.switchPage(pageFocus)
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "agents"}); err != nil {
		t.Fatalf("ui.page.goto(agents): %v", err)
	}
	if u.a.ui.page != pageAgents {
		t.Fatalf("ui.page.goto(agents) opened %q, want %q", u.a.ui.page, pageAgents)
	}
	for _, target := range []string{"panes", "by_pane"} {
		u.a.switchPage(pageFocus)
		if err := u.a.runAction("ui.page.goto", map[string]any{"page": target}); err != nil {
			t.Fatalf("ui.page.goto(%q): %v", target, err)
		}
		if u.a.ui.page != pageByPane {
			t.Fatalf("ui.page.goto(%q) opened %q, want %q", target, u.a.ui.page, pageByPane)
		}
	}

	// Opt-out (ui.always_show_agents_in_nav=false with ui.panes_replaces_agents=true) hides Agents and redirects goto("agents") to Panes.
	u.set("setting", domain.AlwaysShowAgentsInNavSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	for _, p := range u.a.ui.standardMainPages() {
		if p.id == pageAgents {
			t.Fatalf("Agents should be hidden when ui.always_show_agents_in_nav=false: %+v", u.a.ui.standardMainPages())
		}
	}
	u.a.switchPage(pageFocus)
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "agents"}); err != nil {
		t.Fatalf("opt-out ui.page.goto(agents): %v", err)
	}
	if u.a.ui.page != pageByPane {
		t.Fatalf("opt-out ui.page.goto(agents) opened %q, want %q", u.a.ui.page, pageByPane)
	}

	// Opting out of ui.panes_replaces_agents=false restores Agents even when ui.always_show_agents_in_nav=false.
	u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "agents"}); err != nil {
		t.Fatalf("panes_replaces_agents=false ui.page.goto(agents): %v", err)
	}
	if u.a.ui.page != pageAgents {
		t.Fatalf("panes_replaces_agents=false ui.page.goto(agents) opened %q, want %q", u.a.ui.page, pageAgents)
	}
}
