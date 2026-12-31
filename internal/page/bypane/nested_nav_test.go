package bypane

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func nestedShop() *data {
	d := shop()
	d.pages = [][2]string{
		{"1", "Tasks"},
		{"2", "Agents"},
		{"3", "Panes"},
		{"4", "Decisions"},
	}
	d.add("pr", "pr-1", 2*time.Minute, map[string]any{"paneId": "pane-ask", "title": "One-step checkout PR", "status": "open"})
	d.add("service", "svc-1", 1*time.Minute, map[string]any{"paneId": "pane-ask", "title": "dev-server", "status": "running"})
	return d
}

// 1. Freshly spawned panes with parentId != "" and 0 turns must NOT be hidden.
func TestFreshChildPaneWithZeroTurnsIsShown(t *testing.T) {
	d := shop()
	d.live = append(d.live, domain.Record{
		Kind:      "pane",
		ID:        "pane-fresh-child",
		CreatedAt: noon.Add(10 * time.Minute),
		UpdatedAt: noon.Add(10 * time.Minute),
		Props: map[string]any{
			"title":     "fresh worker",
			"runStatus": "running",
			"parentId":  "pane-boss",
			"taskId":    "task-1",
		},
	})
	d.epoch++

	r := load(d, shelf{})
	if r.rowOf("pane-fresh-child") < 0 {
		t.Fatalf("fresh child pane with parentId and 0 turns was hidden from panes(): %+v", r.panes())
	}

	p := open(d, 132, 36)
	scr := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(scr, "fresh worker") {
		t.Fatalf("fresh child pane missing from nested rail:\n%s", scr)
	}
}

// 2. Nested nav j/k moves through panes & EVERYWHERE pages, h emits FocusNav, l enters stage,
// h from stage returns to sidePanes, enter on EVERYWHERE page emits GoTo.
func TestNestedNavRailMotionAndEverywherePages(t *testing.T) {
	d := nestedShop()
	p := open(d, 132, 36)
	scr := strings.Join(frame(p, d, 132, 36), "\n")
	for _, want := range []string{"‹ Pages", "Panes", "NEEDS YOU", "WORKING", "PANES", "CLOSED", "EVERYWHERE", "Tasks", "Overview"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("nested layout missing %q:\n%s", want, scr)
		}
	}
	for _, hidden := range []string{"● Live", "Artifacts"} {
		if strings.Contains(scr, hidden) {
			t.Fatalf("simplified agent pane should hide %q tab:\n%s", hidden, scr)
		}
	}

	// h / focus_nav from sidePanes emits page.FocusNav{}.
	if eff := p.Do(page.Command{Name: "focus_nav"}, d); len(eff) != 1 || eff[0] != (page.FocusNav{}) {
		t.Fatalf("focus_nav from sidePanes = %#v, want [FocusNav{}]", eff)
	}
	if eff := p.Do(page.Column{Step: -1}, d); len(eff) != 1 || eff[0] != (page.FocusNav{}) {
		t.Fatalf("Column{-1} from sidePanes = %#v, want [FocusNav{}]", eff)
	}
	if eff := p.Do(page.Click{Kind: "nav_back"}, d); len(eff) != 1 || eff[0] != (page.FocusNav{}) {
		t.Fatalf("nav_back click = %#v, want [FocusNav{}]", eff)
	}

	// Move cursor in rail to second pane ("slides" in WORKING) -> updates paneID & det live.
	p.Do(page.Select{Index: 1}, d)
	if p.paneID != "pane-work" || p.det.pane().title != "slides" {
		t.Fatalf("Select{1} got paneID=%q title=%q, want pane-work / slides", p.paneID, p.det.pane().title)
	}

	// l enters Focus Stage (overview -> sideContent); h at left edge returns to sidePanes.
	p.Do(page.Command{Name: "inside"}, d)
	if f := p.Facts(d); f.Extra["side"] != sideContent || f.Extra["nested"] != "true" {
		t.Fatalf("inside from rail got facts=%+v", f.Extra)
	}
	// pane-work has 0 turns, so h on stopTalk crosses immediately back to sidePanes.
	p.Do(page.Column{Step: -1}, d)
	if p.side != sidePanes {
		t.Fatalf("h at left edge of stage did not return to sidePanes, got side=%q", p.side)
	}

	// On pane-ask (3 turns), h steps through turns 3->2->1 and one more h at oldest (at==0) crosses back to sidePanes.
	p.Do(page.Select{Index: 0}, d)
	p.Do(page.Command{Name: "inside"}, d)
	p.Do(page.Column{Step: -1}, d)
	p.Do(page.Column{Step: -1}, d)
	if p.side != sideContent || p.read.At(p.shown()) != 0 {
		t.Fatalf("expected to stay in content at oldest exchange (0), got side=%q at=%d", p.side, p.read.At(p.shown()))
	}
	p.Do(page.Column{Step: -1}, d)
	if p.side != sidePanes {
		t.Fatalf("h at oldest exchange (at==0) should cross back to sidePanes, got side=%q", p.side)
	}

	// Navigate down to an EVERYWHERE page row and press enter -> emits GoTo.
	nav := p.navList(d)
	pageIdx := -1
	for i, it := range nav.Items {
		if it.IsPage() && it.PageID == "tasks" {
			pageIdx = i
			break
		}
	}
	if pageIdx < 0 {
		t.Fatalf("Tasks page missing from EVERYWHERE rail items: %+v", nav.Items)
	}
	p.Do(page.Select{Index: pageIdx}, d)
	if eff := p.Do(page.Command{Name: "open"}, d); len(eff) != 1 || eff[0] != (page.GoTo{Page: "tasks"}) {
		t.Fatalf("enter on EVERYWHERE Tasks row = %#v, want [GoTo{Page: tasks}]", eff)
	}
	if eff := p.Do(page.Click{Kind: "nav_page", ID: "agents"}, d); len(eff) != 1 || eff[0] != (page.GoTo{Page: "agents"}) {
		t.Fatalf("nav_page click = %#v, want [GoTo{Page: agents}]", eff)
	}
}

// 3. Focus Stage tabs (overview, live, artifacts) switch via tab/backtab, k->tabbar, and stage_tab click when bypane.simplify_tabs=false.
func TestNestedFocusStageTabsLiveAndArtifacts(t *testing.T) {
	d := nestedShop()
	d.disable(domain.ByPaneSimplifyTabsSetting)
	p := open(d, 132, 36)
	p.Do(page.Command{Name: "inside"}, d) // enter overview (sideContent)

	// tab cycles overview -> live (sideTerminal) -> artifacts (sideContent) -> overview.
	p.Do(page.Command{Name: "stage_tab", N: 1}, d)
	if p.activeStageTab() != tabLive || p.side != sideTerminal {
		t.Fatalf("tab from overview -> tab=%q side=%q, want live/terminal", p.activeStageTab(), p.side)
	}
	_, terms := drawWithTerm(p, d, 132, 36)
	if len(terms) != 1 || terms[0].Pane != "pane-ask" || !terms[0].Focused {
		t.Fatalf("Live tab should request focused terminal for pane-ask, got %+v", terms)
	}
	// enter in Live tab attaches in-place.
	if eff := p.Do(page.Command{Name: "open"}, d); len(eff) != 1 || eff[0] != (page.Attach{Pane: "pane-ask", OnAgents: false}) {
		t.Fatalf("enter in Live tab = %#v, want Attach{pane-ask, OnAgents:false}", eff)
	}

	// tab -> artifacts (sideContent), j/k navigates, enter opens record.
	p.Do(page.Command{Name: "stage_tab", N: 1}, d)
	if p.activeStageTab() != tabArtifacts || p.side != sideContent {
		t.Fatalf("tab from live -> tab=%q side=%q, want artifacts/content", p.activeStageTab(), p.side)
	}
	artScreen := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(artScreen, "ARTIFACTS") || !strings.Contains(artScreen, "One-step checkout PR") || !strings.Contains(artScreen, "dev-server") {
		t.Fatalf("Artifacts tab missing linked artifacts:\n%s", artScreen)
	}
	// First artifact is the document -> enter opens it; selecting the open decision follows it.
	if eff := p.Do(page.Command{Name: "open"}, d); len(eff) != 1 || eff[0].(page.Open).Ref.ID != "doc-0" {
		t.Fatalf("enter on first artifact (document) = %#v", eff)
	}
	arts := p.artifacts(d)
	askIdx := -1
	for i, rec := range arts {
		if rec.ID == "ques-1" {
			askIdx = i
			break
		}
	}
	if askIdx < 0 {
		t.Fatalf("open decision ques-1 missing from artifacts: %+v", arts)
	}
	p.Do(page.Select{Index: askIdx}, d)
	if eff := p.Do(page.Command{Name: "open"}, d); len(eff) != 1 || eff[0].(page.Open).Ref.ID != "ques-1" {
		t.Fatalf("enter on decision artifact = %#v", eff)
	}

	// k at top of artifacts enters sideTabBar; h/l moves tabs; h at overview returns to sidePanes.
	p.Do(page.Select{Index: 0}, d)
	p.Do(page.Command{Name: "move", N: -1}, d) // up into sideTabBar
	if p.side != sideTabBar {
		t.Fatalf("k at top of artifacts should enter sideTabBar, got side=%q", p.side)
	}
	p.Do(page.Command{Name: "tabbar_col", N: -1}, d) // artifacts -> live
	p.Do(page.Command{Name: "tabbar_col", N: -1}, d) // live -> overview
	if p.activeStageTab() != tabOverview || p.side != sideTabBar {
		t.Fatalf("h h in tabbar got tab=%q side=%q", p.activeStageTab(), p.side)
	}
	p.Do(page.Command{Name: "tabbar_col", N: -1}, d) // at overview -> crosses left into sidePanes
	if p.side != sidePanes {
		t.Fatalf("h at tab 0 in tabbar should return to sidePanes, got side=%q", p.side)
	}

	// From overview top row (stopWork row 0), k enters sideTabBar; l moves to live; j enters sideTerminal; backtab returns to overview.
	p.Do(page.Command{Name: "inside"}, d)
	p.stop, p.row = stopWork, "task-1"
	p.Do(page.Command{Name: "move", N: -1}, d)
	if p.side != sideTabBar {
		t.Fatalf("k at top of overview should enter sideTabBar, got side=%q", p.side)
	}
	p.Do(page.Command{Name: "tabbar_col", N: 1}, d)
	p.Do(page.Command{Name: "enter_stage"}, d)
	if p.activeStageTab() != tabLive || p.side != sideTerminal {
		t.Fatalf("j/enter on Live in tabbar got tab=%q side=%q", p.activeStageTab(), p.side)
	}
	p.Do(page.Command{Name: "stage_tab", N: -1}, d)
	if p.activeStageTab() != tabOverview || p.side != sideContent {
		t.Fatalf("backtab from Live got tab=%q side=%q", p.activeStageTab(), p.side)
	}

	// stage_tab click switches tab and enters stage; Keep + Resume preserves stageTab and navKey.
	p.Do(page.Click{Kind: "stage_tab", ID: tabArtifacts}, d)
	if p.activeStageTab() != tabArtifacts || p.side != sideContent {
		t.Fatalf("stage_tab click got tab=%q side=%q", p.activeStageTab(), p.side)
	}
	raw, err := json.Marshal(p.Keep(d))
	if err != nil {
		t.Fatal(err)
	}
	resumed := newPage()
	resumed.Resume(raw, d)
	if resumed.shell.Tab() != tabArtifacts || resumed.shell.NavKey() != p.shell.NavKey() {
		t.Fatalf("Resume lost nested state: stageTab=%q navKey=%q (want %q %q)", resumed.shell.Tab(), resumed.shell.NavKey(), tabArtifacts, p.shell.NavKey())
	}

	// Closed pane on Live tab renders clean dim empty-state message with no terminal request.
	nav := p.navList(d)
	closedIdx := nav.RowOfKey("closed:pane-old")
	p.Do(page.Click{Kind: "nav_pane", ID: "closed:pane-old", Index: closedIdx}, d)
	p.Do(page.Click{Kind: "stage_tab", ID: tabLive}, d)
	scrClosed, closedTerms := drawWithTerm(p, d, 132, 36)
	if len(closedTerms) != 0 || !strings.Contains(scrClosed, "This pane is closed") {
		t.Fatalf("closed pane Live tab got terms=%+v:\n%s", closedTerms, scrClosed)
	}
}

// 4. Opt-out (ui.nested_pane_nav = false) renders the classic declarative layout verbatim.
func TestNestedNavOptOutRendersClassicLayout(t *testing.T) {
	d := nestedShop()
	d.disable(domain.NestedPaneNavSetting)
	p := open(d, 132, 36)
	scr := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(scr, "3 open") {
		t.Fatalf("classic layout should show '3 open':\n%s", scr)
	}
	if strings.Contains(scr, "‹ Pages") || strings.Contains(scr, "EVERYWHERE") {
		t.Fatalf("opt-out must not render nested rail chrome:\n%s", scr)
	}
}

// 5. With ui.pane_on_exit=detach an exited pane stays in the Workspace: it goes to CLOSED.
func TestExitedWorkspacePaneIsListedAsClosed(t *testing.T) {
	d := nestedShop()
	d.pane("pane-gone", "finished worker", "exited")
	p := open(d, 132, 36)
	nav := p.navList(d)
	i := nav.RowOfKey("closed:pane-gone")
	if i < 0 || nav.Items[i].Open || nav.RowOfKey("panes:pane-gone") >= 0 {
		t.Fatalf("exited pane must be under CLOSED only, got row %d of %+v", i, nav.Items)
	}
}

// 6. A page row has no record, so the keys of a pane do nothing on it.
func TestEverywhereRowFocusesNoPane(t *testing.T) {
	d := nestedShop()
	p := open(d, 132, 36)
	p.Do(page.Select{Index: p.navList(d).RowOfKey("page:tasks")}, d)
	if f := p.Facts(d); f.HasFocused || f.Focused.ID != "" || f.About == nil || f.About.Title != "Tasks" {
		t.Fatalf("on the row Tasks: focused=%v %v about=%+v", f.HasFocused, f.Focused.Ref(), f.About)
	}
}

func TestShowAndRevealFocusPaneAndExchange(t *testing.T) {
	for _, mode := range []string{"standard", "nested"} {
		t.Run(mode, func(t *testing.T) {
			d := nestedShop()
			if mode == "standard" {
				d.disable(domain.NestedPaneNavSetting)
			}
			p := open(d, 132, 36)
			pane := domain.Record{Kind: "pane", ID: "pane-work"}
			// The target arrives inside the normal sort delay and is not the newest exchange.
			d.add("turn", "turn-late", time.Minute+time.Second, map[string]any{"paneId": "pane-ask", "prompt": "One more question."})
			turn, _ := d.Record(domain.Ref{Kind: "turn", ID: "turn-late"})
			message := domain.Record{Kind: "message", ID: "msg-2", Props: map[string]any{"paneId": "pane-ask", "turnId": "turn-2"}}
			for _, intent := range []func(domain.Record) page.Intent{
				func(rec domain.Record) page.Intent { return page.Show{Record: rec} },
				func(rec domain.Record) page.Intent { return page.Reveal{Record: rec} },
			} {
				p.Do(intent(pane), d)
				if f := p.Facts(d); !f.HasFocused || f.Focused.Ref() != pane.Ref() || f.Extra["message"] != "" {
					t.Fatalf("%T pane focused %v, facts %v", intent(pane), f.Focused.Ref(), f.Extra)
				}
				press(p, d, "terminals")
				p.Do(intent(turn), d)
				if f := p.Facts(d); !f.HasFocused || f.Focused.Ref() != turn.Ref() || f.Extra["pane"] != "pane-ask" || mode == "nested" && f.Extra["stageTab"] != tabOverview {
					t.Fatalf("%T turn focused %v, facts %v", intent(turn), f.Focused.Ref(), f.Extra)
				}
				press(p, d, "mine")
				p.Do(intent(message), d)
				if f := p.Facts(d); f.Extra["message"] != message.ID || f.Focused.ID != message.StringProp("turnId") {
					t.Fatalf("%T message focused %v, facts %v", intent(message), f.Focused.Ref(), f.Extra)
				}
			}
		})
	}
}

func TestByPaneGuardsEscAndColumnCommand(t *testing.T) {
	sp := Spec()
	if sp.KeysFirst {
		t.Fatal("bypane Spec().KeysFirst = true, want false")
	}
	d := shop()
	p := open(d, 132, 40)
	if f := p.Facts(d); f.Guards["side"] != sidePanes || f.Guards["nested"] != "true" || f.Extra["nestedNav"] != "true" {
		t.Fatalf("initial nested facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "inside"}, d)
	if f := p.Facts(d); f.Guards["side"] != sideContent || f.Guards["stop"] != stopTalk {
		t.Fatalf("after inside = guards:%v", f.Guards)
	}
	p.Do(page.Command{Name: "column", N: -1}, d)
	p.Do(page.Command{Name: "esc"}, d)
	if f := p.Facts(d); f.Guards["side"] != sidePanes {
		t.Fatalf("after esc = side %q, want %q", f.Guards["side"], sidePanes)
	}
	effs := p.Do(page.Command{Name: "esc"}, d)
	if len(effs) != 1 {
		t.Fatalf("esc on nested panes = %#v, want FocusNav", effs)
	}
	if _, ok := effs[0].(page.FocusNav); !ok {
		t.Fatalf("esc on nested panes = %T, want page.FocusNav", effs[0])
	}
}

// Simplify Panes page tabs (bypane.simplify_tabs):
// (a) pure shell pane -> Live only,
// (b) agent pane -> Overview only,
// (c) shell pane that later gains an agent harness or turns -> dynamically upgrades to Overview,
// (d) bypane.simplify_tabs=false restores all 3 tabs (Overview, Live, Artifacts) on every pane.
func TestSimplifyTabsShellAgentUpgradeAndOptOut(t *testing.T) {
	d := &data{recs: map[string][]domain.Record{}, reads: new(int)}
	d.live = []domain.Record{
		{
			Kind: "pane", ID: "pane-shell", CreatedAt: noon, UpdatedAt: noon,
			Props: map[string]any{"title": "zsh", "harness": "shell", "runStatus": "idle"},
		},
		{
			Kind: "pane", ID: "pane-agent", CreatedAt: noon.Add(time.Minute), UpdatedAt: noon.Add(time.Minute),
			Props: map[string]any{"title": "Claude Worker", "harness": "claude", "runStatus": "running"},
		},
		{
			Kind: "pane", ID: "pane-shell-turns", CreatedAt: noon.Add(2 * time.Minute), UpdatedAt: noon.Add(2 * time.Minute),
			Props: map[string]any{"title": "dev shell", "harness": "zsh", "runStatus": "idle"},
		},
	}
	d.add("turn", "turn-a1", time.Minute, map[string]any{
		"paneId": "pane-agent", "harness": "claude", "prompt": "Ship feature", "response": "Shipped.",
	})

	p := open(d, 132, 36)

	selectPane := func(id string) {
		t.Helper()
		nav := p.navList(d)
		idx := nav.RowOfPane(id)
		if idx < 0 {
			t.Fatalf("pane %q not found in nav: %+v", id, nav.Items)
		}
		p.Do(page.Select{Index: idx}, d)
		p.Do(page.Settle{W: 132, H: 36}, d)
	}

	// (a) Pure shell pane -> Live tab only; entering stage focuses terminal and requests live PTY.
	selectPane("pane-shell")
	if got := p.activeStageTab(); got != tabLive {
		t.Fatalf("pure shell activeStageTab = %q, want %q", got, tabLive)
	}
	scrShell, shellTerms := drawWithTerm(p, d, 132, 36)
	if !strings.Contains(scrShell, "● Live") {
		t.Fatalf("pure shell missing Live tab:\n%s", scrShell)
	}
	for _, hidden := range []string{"Overview", "Artifacts"} {
		if strings.Contains(scrShell, hidden) {
			t.Fatalf("pure shell must hide %q tab:\n%s", hidden, scrShell)
		}
	}
	if len(shellTerms) != 1 || shellTerms[0].Pane != "pane-shell" {
		t.Fatalf("pure shell Live tab should request pane-shell terminal, got %+v", shellTerms)
	}
	p.Do(page.Command{Name: "inside"}, d)
	if p.side != sideTerminal {
		t.Fatalf("entering stage on pure shell should focus sideTerminal, got %q", p.side)
	}
	p.Do(page.Command{Name: "stage_tab", N: 1}, d)
	if p.activeStageTab() != tabLive {
		t.Fatalf("stage_tab on pure shell must stay on Live, got %q", p.activeStageTab())
	}

	// (b) Agent pane -> Overview tab only; stage_tab stays on Overview; terminals command opens drawer.
	p.Do(page.Command{Name: "esc"}, d)
	selectPane("pane-agent")
	if got := p.activeStageTab(); got != tabOverview {
		t.Fatalf("agent pane activeStageTab = %q, want %q", got, tabOverview)
	}
	scrAgent := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(scrAgent, "Overview") {
		t.Fatalf("agent pane missing Overview tab:\n%s", scrAgent)
	}
	for _, hidden := range []string{"● Live", "Artifacts"} {
		if strings.Contains(scrAgent, hidden) {
			t.Fatalf("agent pane must hide %q tab:\n%s", hidden, scrAgent)
		}
	}
	p.Do(page.Command{Name: "inside"}, d)
	p.Do(page.Command{Name: "stage_tab", N: 1}, d)
	if p.activeStageTab() != tabOverview {
		t.Fatalf("stage_tab on agent pane must stay on Overview, got %q", p.activeStageTab())
	}
	p.Do(page.Command{Name: "terminals"}, d)
	if f := p.Facts(d); f.Extra["drawer"] != "open" || f.Extra["side"] != sideTerminal {
		t.Fatalf("terminals on simplified agent pane should open live drawer, got %+v", f.Extra)
	}
	p.Do(ToggleDrawer(), d)
	p.Do(page.Command{Name: "esc"}, d)

	// (c1) Shell pane that launches an agent (harness updates "shell" -> "agy") dynamically upgrades to Overview.
	selectPane("pane-shell")
	p.Do(page.Command{Name: "inside"}, d)
	if p.activeStageTab() != tabLive || p.side != sideTerminal {
		t.Fatalf("pre-upgrade shell: tab=%q side=%q, want live/terminal", p.activeStageTab(), p.side)
	}
	d.live[0].Props["harness"] = "agy"
	d.epoch++
	p.builtAt = time.Time{} // bypass 300ms sort throttle in unit test
	p.Do(page.Settle{W: 132, H: 36}, d)
	if p.activeStageTab() != tabOverview || p.side != sideContent {
		t.Fatalf("after shell harness upgraded to agy: tab=%q side=%q, want overview/content", p.activeStageTab(), p.side)
	}
	scrUpgraded := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(scrUpgraded, "Overview") || strings.Contains(scrUpgraded, "● Live") {
		t.Fatalf("upgraded shell should show Overview only:\n%s", scrUpgraded)
	}

	// (c2) Shell pane keeping harness="zsh" that gains an agent turn dynamically upgrades to Overview.
	p.Do(page.Command{Name: "esc"}, d)
	selectPane("pane-shell-turns")
	p.Do(page.Command{Name: "inside"}, d)
	if p.activeStageTab() != tabLive || p.side != sideTerminal {
		t.Fatalf("pre-turn zsh shell: tab=%q side=%q, want live/terminal", p.activeStageTab(), p.side)
	}
	d.add("turn", "turn-from-shell", 3*time.Minute, map[string]any{
		"paneId": "pane-shell-turns", "harness": "claude", "prompt": "Started claude inside zsh", "response": "Ready.",
	})
	p.builtAt = time.Time{}
	p.Do(page.Settle{W: 132, H: 36}, d)
	if p.activeStageTab() != tabOverview || p.side != sideContent {
		t.Fatalf("after zsh shell gained agent turn: tab=%q side=%q, want overview/content", p.activeStageTab(), p.side)
	}

	// (d) Opt-out (bypane.simplify_tabs = false) restores all 3 tabs on both shell and agent panes.
	d.live[0].Props["harness"] = "shell" // restore pure shell
	d.disable(domain.ByPaneSimplifyTabsSetting)
	d.epoch++
	p.builtAt = time.Time{}
	p.Do(page.Command{Name: "esc"}, d)
	for _, id := range []string{"pane-shell", "pane-agent"} {
		selectPane(id)
		scrOptOut := strings.Join(frame(p, d, 132, 36), "\n")
		for _, want := range []string{"Overview", "● Live", "Artifacts"} {
			if !strings.Contains(scrOptOut, want) {
				t.Fatalf("opt-out on %s missing %q tab:\n%s", id, want, scrOptOut)
			}
		}
	}
}

func TestByPaneAutoMarkReadAndPreviewInvariant(t *testing.T) {
	d := nestedShop()
	d.add("turn", "turn-unread", 4*time.Minute, map[string]any{
		"paneId": "pane-ask", "harness": "claude", "status": "done", "unread": true, "prompt": "Check", "response": "Checked",
	})
	p := open(d, 132, 36)

	hasTurnReadPatch := func(effs []page.Effect) bool {
		for _, e := range effs {
			if pt, ok := e.(page.Patch); ok && pt.Ref == (domain.Ref{Kind: "turn", ID: "turn-unread"}) && pt.Props["unread"] == false {
				return true
			}
		}
		return false
	}

	// Rail preview (SideNavSelect Preview=true and nested Select in sidePanes) MUST NOT emit read patches.
	if eff := p.Do(page.SideNavSelect{ID: "pane-ask", Preview: true}, d); hasTurnReadPatch(eff) {
		t.Fatalf("SideNavSelect preview must not mark read: %#v", eff)
	}
	if eff := p.Do(page.Select{Index: 0}, d); hasTurnReadPatch(eff) {
		t.Fatalf("nested rail Select preview must not mark read: %#v", eff)
	}

	// Opening terminal drawer marks pane read when ui.live_pane_auto_read is true.
	if eff := p.Do(ToggleDrawer(), d); !hasTurnReadPatch(eff) {
		t.Fatalf("opening drawer should mark pane-ask finished turn read, got %#v", eff)
	}
	p.Do(ToggleDrawer(), d) // close drawer

	// Switching to Live tab (terminals command) marks pane read when ui.live_pane_auto_read is true.
	if eff := p.Do(page.Command{Name: "terminals"}, d); !hasTurnReadPatch(eff) {
		t.Fatalf("switching to Live tab should mark pane-ask finished turn read, got %#v", eff)
	}

	// Clicking a turn activates it and marks it read when ui.view_auto_read is true.
	if eff := p.Do(page.Click{Kind: "turn", ID: "turn-unread"}, d); !hasTurnReadPatch(eff) {
		t.Fatalf("clicking unread turn should mark it read, got %#v", eff)
	}

	// Direct click in ByPane's pane list marks pane read when ui.view_auto_read is true.
	nav := p.navList(d)
	askIdx := nav.RowOfPane("pane-ask")
	if eff := p.Do(page.Click{Kind: "nav_pane", ID: nav.Items[askIdx].Key, Index: askIdx}, d); !hasTurnReadPatch(eff) {
		t.Fatalf("direct nav_pane click should mark pane-ask read, got %#v", eff)
	}

	// Opt-outs suppress automatic read patches.
	d.disable(domain.LivePaneAutoReadSetting)
	d.disable(domain.ViewAutoReadSetting)
	p.Do(ToggleDrawer(), d) // close if open
	if eff := p.Do(page.Command{Name: "terminals"}, d); hasTurnReadPatch(eff) {
		t.Fatalf("ui.live_pane_auto_read=false must not mark read: %#v", eff)
	}
	if eff := p.Do(page.Click{Kind: "turn", ID: "turn-unread"}, d); hasTurnReadPatch(eff) {
		t.Fatalf("ui.view_auto_read=false must not mark turn read: %#v", eff)
	}
}
