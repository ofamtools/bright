package app

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
)

// tabsAtTop is for tests that look at the tabs in the top bar, or at fixed columns of a page.
func tabsAtTop(t *testing.T, a *App) {
	t.Helper()
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.TabsPlaceSetting}, "value", domain.TabsAtTop); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
}

func newSideTabsUI(t *testing.T, w, h int) *pageTabsUI {
	u := newPageTabsUI(t, w)
	u.set("setting", domain.TabsPlaceSetting, "value", domain.TabsAtSide)
	u.resize(w, h)
	u.screen()
	return u
}

// side is the text of the list, w columns wide.
func (u *pageTabsUI) side(w int) string {
	u.t.Helper()
	var out strings.Builder
	for _, line := range strings.Split(u.screen(), "\n") {
		cells := []rune(line)
		out.WriteString(string(cells[:min(w, len(cells))]) + "\n")
	}
	return out.String()
}

func (u *pageTabsUI) wantSide(w int, has ...string) {
	u.t.Helper()
	side := u.side(w)
	for _, s := range has {
		at := strings.Index(side, s)
		if at < 0 {
			u.t.Fatalf("%q is not in the list, or not in this order:\n%s", s, u.screen())
		}
		side = side[at+len(s):]
	}
}

func (u *pageTabsUI) wantWidth(want int) {
	u.t.Helper()
	u.screen()
	if got := u.a.sideTabsWidth(u.w); got != want {
		u.t.Fatalf("the list takes %d columns, want %d:\n%s", got, want, u.screen())
	}
}

func TestSideTabsFollowTheSizeOfTheWindow(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.make("Audit", "Roadmap")
	u.set("setting", domain.SideNavCustomPagesSetting, "value", "pinned_only")
	u.set("page", "roadmap", "pinned", true)
	u.wantSide(22, "1 Focus", "2 Panes", "4 Agents", "9 Decisions", "Today", "NEW FROM AGENTS", "● Audit", "CUSTOM PAGES", "Roadmap")
	u.want(" Tasks", "Focus", "Audit")

	u.resize(132, 40)
	u.wantWidth(foldedTabs)
	u.wantSide(6, "1", "9", "●Au", "Ro")
	u.resize(80, 26)
	u.wantWidth(0)
	u.want("mabuchii   » Tasks  +2 new")
	u.set("setting", "ui.nested_nav_brand", "value", false)
	if got := u.screen(); strings.Contains(got, "mabuchii") || !strings.Contains(got, "» Tasks  +2 new") {
		t.Fatalf("the name stayed with ui.nested_nav_brand off:\n%s", got)
	}

	u.press("g", "\\")
	u.wantWidth(0) // it lies over the page
	for h := 35; h <= 38; h++ {
		u.resize(80, h)
		u.a.screen.Invalidate()
		u.wantSide(22, "1 Focus", "● Audit")
	}
	u.press("esc")
	if strings.Contains(u.screen(), "1 Focus") {
		t.Fatalf("the list stayed over the page:\n%s", u.screen())
	}
	u.press("g", "|")
	u.wantWidth(22)
	u.press("g", "|")
	u.wantWidth(0)
}

// Folding belongs to one window. The next one starts with it, and the history has none of it.
func TestSideTabsKeepWhatThisWindowChose(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	window := func() *pageTabsUI {
		cat, pipe := catalog.NewDefault(), pipeline.NewEngine(u.st, nil, nil)
		a := New(Options{Store: u.st, Catalog: cat, Mux: u.mux, Pipeline: pipe, Dispatcher: dispatch.New(u.st, cat, u.mux, pipe)})
		w := &pageTabsUI{hubUI: &hubUI{uiHarness: &uiHarness{t: t, st: u.st, a: a}, mux: u.mux}, agent: u.agent}
		w.resize(180, 40)
		w.screen()
		return w
	}
	other := window()
	history := func() int {
		evs, err := u.st.Events(t.Context(), 5000)
		if err != nil {
			t.Fatal(err)
		}
		return len(evs)
	}
	before := history()
	u.press("g", "|")
	u.wantWidth(foldedTabs)
	other.wantWidth(22)
	window().wantWidth(foldedTabs)
	if after := history(); after != before {
		t.Errorf("folding the list left %d rows in the history", after-before)
	}

	u.press("g", "|")
	u.wantWidth(22)
	u.a.HandleKeyForTest(keymap.MouseClick(21, 20))
	u.a.HandleKeyForTest(keymap.Key{Name: "mouse:release", Mouse: keymap.MouseEvent{Kind: keymap.MouseRelease, X: 29, Y: 20}})
	u.wantWidth(30)
	u.set("setting", domain.SideTabsWideSetting, "value", domain.SideTabsHidden)
	u.wantWidth(30)
	window().wantWidth(0)
}

func TestSideTabsKeys(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
	u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.add("task", "t-1", map[string]any{"title": "Ship it", "status": "todo"})
	u.mux.add("p-1", "One", "t-1", "needs_input")
	u.set("setting", domain.SideNavCustomPagesSetting, "value", "pinned_only")
	u.make("Audit", "Notes")

	u.press("g", "\\", "k")
	u.wantSide(22, "▌4 Agents", "1")
	u.press("space", "j", "j")
	u.wantSide(22, "4 Agents", "All panes", "▌  ? Ship it")
	u.press("enter")
	if got := u.a.agentsFacts().Extra["workspace"]; u.a.ui.page != pageAgents || got != "t-1" || u.a.sideTabs.HasKeys() {
		t.Fatalf("enter on a task opened %q with the panes of %q", u.a.ui.page, got)
	}

	u.press("g", "\\", "space", "G", "p")
	if !u.get("page", "audit").BoolProp("pinned") {
		t.Fatalf("p did not pin the page:\n%s", u.screen())
	}
	u.press("G", "k", "k", "x")               // past the head of Custom pages
	u.press("g", "g", "j", "j", "j", "enter") // brand -> fold -> + New Pane -> 1 Focus
	if u.a.ui.page != pageFocus || strings.Contains(u.side(22), "Notes") {
		t.Fatalf("x did not close the tab, or enter did not open Focus:\n%s", u.screen())
	}

	u.press("g", "5", "g", "\\", "i")
	if u.a.ui.majorMode == "insert" && u.a.sideTabs.HasKeys() {
		t.Fatal("the list has the keys while you write")
	}
}

// A key in the list is about the row, never about what has the focus in the page behind it.
func TestSideTabsKeysActOnTheirRow(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.add("task", "t-1", map[string]any{"title": "Behind", "status": "todo"})
	u.add("task", "t-2", map[string]any{"title": "Of the row", "status": "todo"})
	u.mux.add("p-1", "One", "t-2", "running")
	u.make("Audit")
	u.screen()
	if rec, _ := u.a.focusedRecord(); rec.ID != "t-1" {
		t.Fatalf("the page has the focus on %q", rec.ID)
	}
	behind := func() string { return fmt.Sprint(u.get("task", "t-1")) }
	before := behind()
	on := func(row string, keys ...string) string {
		t.Helper()
		if !u.a.sideTabs.HasKeys() {
			u.press("g", "\\")
		}
		u.a.sideTabs.GoTo(row)
		u.press(keys...)
		return u.screen()
	}
	u.press("g", "\\")
	u.a.sideTabs.Toggle(domain.PagesTask)
	for _, row := range []string{"focus", "tasks", allPanes} {
		for _, keys := range []string{"e", "*", "g *", "#", "@", "x", "p", "n", "y y", "g M", "g K", "g r", "g b", "s", "a"} {
			got := on(row, strings.Fields(keys)...)
			if u.a.ui.hasOverlay() || !u.a.sideTabs.HasKeys() || behind() != before {
				t.Fatalf("%s on %q did something:\n%s", keys, row, got)
			}
		}
	}
	on("focus", "d")
	if !strings.Contains(u.get("setting", domain.HiddenPagesSetting).StringProp("value"), "focus") || behind() != before {
		t.Errorf("d did not hide Focus independently of the task:\n%s", u.screen())
	}
	if got := on("task:t-2", "*"); !strings.Contains(got, "list of pages › task") || !u.get("task", "t-2").BoolProp("starred") {
		t.Errorf("* and the inspector are not about the task of the row:\n%s", got)
	}
	on("page:audit", "d")
	if rec := u.get("page", "audit"); !rec.BoolProp("hidden") || rec.BoolProp("archived") || behind() != before {
		t.Errorf("d is not about the page of the row:\n%s", u.screen())
	}
}

// With the tabs at the top, [ and ] go through them as they stand there: pinned before new.
// The window is wide enough for a tab of a page that was not looked at: in a narrower one it is
// only counted in +N new, and ] has no tab to go to.
func TestStepPageFollowsThePlaceOfTheTabs(t *testing.T) {
	u := newSideTabsUI(t, 220, 40)
	u.make("Audit", "Roadmap")
	u.set("setting", domain.SideNavCustomPagesSetting, "value", "pinned_only")
	u.set("page", "roadmap", "pinned", true)
	for _, tc := range []struct{ place, want string }{ // at the top first, while Audit is still new
		{domain.TabsAtTop, "roadmap audit"},
		{domain.TabsAtSide, "audit roadmap"},
	} {
		place, want := tc.place, tc.want
		u.set("setting", domain.TabsPlaceSetting, "value", place)
		u.screen()
		u.press("g", "9", "t", "t")
		for range len(domain.MorePages()) { // the pages of Mabuchii without a number
			if u.a.ui.onPage(pageCustom) {
				break
			}
			u.press("t", "t")
		}
		first := u.a.openPageID()
		u.press("t", "t")
		if got := first + " " + u.a.openPageID(); got != want {
			t.Errorf("%s: t t opened %q, want %q", place, got, want)
		}
	}
}

// lit are the names of the rows that are drawn as the open page.
func (u *pageTabsUI) lit(w int) []string {
	u.t.Helper()
	lines := strings.Split(u.side(w-1), "\n")
	var out []string
	for y := 1; y < u.h-1; y++ {
		if u.a.screen.CellAt(1, y).BG == render.DefaultPalette().Accent {
			out = append(out, strings.TrimSpace(lines[y]))
		}
	}
	return out
}

// Every page of the list is one stop of ] and [, and one row is lit on each, also for a page
// that is a tab of Work or Pipelines and has a row of its own.
func TestStepPageVisitsEveryRowOnce(t *testing.T) {
	for _, tc := range []struct {
		name, tabs string
		ownPage    bool
		pins       string
	}{
		{"pinned", domain.DefaultPipelinesTabs, true, "by_pane,coordination,whatsnew"},
		{"not pinned", domain.DefaultPipelinesTabs, true, "by_pane"},
		{"tabs of Work and Pipelines pinned", "helpers, lanes, pipelines", false, "by_pane,whatsnew,helpers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newSideTabsUI(t, 180, 60)
			u.set("setting", domain.NestedPaneNavSetting, "value", false)
			u.make("Audit", "Roadmap")
			u.set("setting", domain.SideNavCustomPagesSetting, "value", "pinned_only")
			u.set("page", "roadmap", "pinned", true)
			u.set("setting", "ui.pinned_pages", "value", tc.pins)
			u.set("setting", domain.WhatsNewOwnPageSetting, "value", tc.ownPage)
			u.set("setting", domain.PipelinesTabsSetting, "value", tc.tabs)
			u.a.refreshCacheIfNeeded()
			u.press("g", "1")
			var want []string
			for _, p := range u.a.pageRows() {
				want = append(want, p.Title)
			}
			all := strings.Join(want, ", ")
			for _, name := range []string{"Work", "Pull requests", u.a.ui.noiseTitle(), "What's new", "Panes", "Roadmap"} {
				if strings.Count(all, name) != 1 {
					t.Fatalf("%s is not in the list once: %s", name, all)
				}
			}
			for _, dir := range []struct {
				keys []string
				name string
				step int
			}{
				{[]string{"t", "t"}, "t t", 1},
				{[]string{"t", "T"}, "t T", -1},
			} {
				for i := range len(want) + 1 {
					row := want[((i*dir.step)%len(want)+len(want))%len(want)]
					if got := u.lit(22); len(got) != 1 || !strings.Contains(got[0], row) {
						t.Fatalf("stop %d of %s: lit is %q, want %s:\n%s", i, dir.name, got, row, u.screen())
					}
					if i < len(want) {
						u.press(dir.keys...)
					}
				}
			}
			u.a.openWhatsNew()
			u.a.toggleSideGroup(groupTarget + domain.PagesPinned)
			if got := u.lit(22); len(got) != 1 || !strings.Contains(got[0], "What's new") {
				t.Errorf("with the group closed %q is lit", got)
			}
		})
	}
}

// ctrl+w h goes to the left inside a page first, and only from its left edge into the list.
func TestWindowLeftEntersTheListOnlyFromTheEdge(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.add("decision", "d-1", map[string]any{"title": "Which?", "status": "open", "choices": []any{"A", "B"}})
	u.add("task", "t-1", map[string]any{"title": "Ship it", "status": "todo"})
	u.mux.add("p-1", "One", "t-1", "running")
	u.mux.add("p-2", "Two", "t-1", "running")
	// Only where the focus is: the numbers of the system page change by themselves.
	focus := func() string {
		var out strings.Builder
		u.screen()
		pal := render.DefaultPalette()
		for y := 1; y < 38; y++ {
			for x := 22; x < 144; x++ {
				if c := u.a.screen.CellAt(x, y); c.FG == pal.Focus || c.BG == pal.FocusBg {
					out.WriteByte('*')
				} else {
					out.WriteByte(' ')
				}
			}
			out.WriteByte('\n')
		}
		return out.String()
	}
	pages := pageOrder
	for _, aux := range pinnableAuxPages {
		pages = append(pages[:len(pages):len(pages)], mainPage{id: aux.id})
	}
	for _, p := range pages {
		u.a.switchPage(p.id)
		u.uiHarness.waitFor(func() bool {
			screen := u.screen()
			return !strings.Contains(screen, "Reading the") && !strings.Contains(screen, "Measuring…")
		})
		for range 4 {
			u.press("ctrl+w", "l")
		}
		for range 6 {
			before := focus()
			u.press("ctrl+w", "h")
			if !u.a.sideTabs.HasKeys() {
				continue
			}
			u.press("ctrl+w", "l")
			if after := focus(); after != before {
				t.Errorf("%s: ctrl+w h moved in the page and into the list:\n%s\n%s\n%s", p.id, before, after, u.screen())
			}
			u.press("ctrl+w", "h")
			break
		}
		if !u.a.sideTabs.HasKeys() {
			t.Errorf("%s: ctrl+w h never reached the list", p.id)
		}
		u.press("esc")
	}
}

func TestSideTabsMouse(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.make("Audit")
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "tab", "data", -1))
	if u.a.ui.page != pageData || u.a.sideTabs.HasKeys() {
		t.Fatalf("a click opened %q", u.a.ui.page)
	}
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, "group:new", -1))
	if strings.Contains(u.side(22), "Audit") {
		t.Fatalf("a click did not close the group:\n%s", u.screen())
	}
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, "fold", -1))
	u.wantWidth(foldedTabs)
}

// A pane gets one new size when the list folds, and none while you go through the pages.
func TestSideTabsResizeAPaneOnce(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", domain.NestedPaneNavSetting, "value", false)
	u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	m := &trackingMux{hubMux: *u.mux}
	m.add("p-1", "One", "", "running")
	u.a.mux = m
	frames := func(keys ...string) int {
		u.press(keys...)
		m.resizes = nil
		var last resizeCall
		changes := 0
		for range 4 {
			u.a.RenderFrame(io.Discard)
			for _, r := range m.resizes {
				if r != last {
					changes, last = changes+1, r
				}
			}
			m.resizes = nil
		}
		return changes
	}
	u.press("g", "4")
	if frames("j") == 0 {
		t.Fatal("no pane was drawn")
	}
	open := m.lastSize(u)
	if n := frames("g", "|"); n != 1 {
		t.Errorf("folding gave %d sizes", n)
	}
	if folded := m.lastSize(u); folded.cols != open.cols+22-foldedTabs {
		t.Errorf("folding made %v of %v", folded, open)
	}
	folded := m.lastSize(u)
	u.press("g", "\\")
	if over := m.lastSize(u); over != folded {
		t.Errorf("the list over the page made %v of %v", over, folded)
	}
	u.press("esc", "g", "5", "g", "4")
	if again := m.lastSize(u); again != folded {
		t.Errorf("going through pages made %v of %v", again, folded)
	}
}

func (m *trackingMux) lastSize(u *pageTabsUI) (last resizeCall) {
	m.resizes = nil
	u.a.RenderFrame(io.Discard)
	if len(m.resizes) > 0 {
		last = m.resizes[len(m.resizes)-1]
	}
	return last
}

func TestSideTabsStayCheap(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	for i := range 300 {
		u.add("page", "p"+string(rune('a'+i%26))+strings.Repeat("x", i/26), map[string]any{"title": "Page", "pinned": i%10 == 0})
	}
	u.screen()
	start := time.Now()
	for range 50 {
		u.a.sideRows()
	}
	if each := time.Since(start) / 50; each > 2*time.Millisecond {
		t.Errorf("the list takes %v of every frame", each)
	}
}

func TestSideTabsBrandBarSpacingAndNewPaneAction(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	pal := u.a.ui.currentPalette()
	w := u.a.sideTabsWidth(180)
	u.screen()

	// 1. Expanded mabuchii header bar spans full left-nav width X=0..w-2 up to border │.
	for x := range w - 1 {
		if got := u.a.screen.CellAt(x, 0).BG; got != pal.Accent {
			t.Fatalf("brand bar cell (%d, 0) BG = %v, want Accent %v", x, got, pal.Accent)
		}
	}
	if got := u.a.screen.CellAt(w-3, 0).Rune; got != '«' {
		t.Fatalf("fold icon at (%d, 0) = %q, want '«'", w-3, got)
	}
	if got := u.a.screen.CellAt(w-1, 0).Rune; got != '│' {
		t.Fatalf("right border at (%d, 0) = %q, want '│'", w-1, got)
	}
	if r := u.a.brand.place(); r.X != 0 || r.Y != 0 || r.W != w-1 {
		t.Fatalf("brand.place() = %+v, want X=0 Y=0 W=%d", r, w-1)
	}
	// Update gradient also spans the full bar X=0..w-2 with zero trailing gap.
	u.outdated(true, false)
	u.screen()
	if r := u.a.brand.place(); r.X != 0 || r.W != w-1 {
		t.Fatalf("outdated brand.place() = %+v, want X=0 W=%d", r, w-1)
	}
	if got := u.cells(u.a.brand.place()); backgrounds(got) != w-1 {
		t.Fatalf("outdated full-width brand bar has %d distinct backgrounds, want %d", backgrounds(got), w-1)
	}
	u.outdated(false, false)
	u.screen()

	rowText := func(y int) string {
		var b strings.Builder
		for x := range w - 1 {
			r := u.a.screen.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		return b.String()
	}

	// 2. Always 1 blank line below mabuchii (Y=1), + New Pane button at Y=2,
	//    1 blank line below it (Y=3), ▾ PAGES at Y=4, 1 Focus at Y=5.
	if got := strings.TrimSpace(rowText(1)); got != "" {
		t.Fatalf("Y=1 below mabuchii must be blank, got %q", got)
	}
	if got := rowText(2); !strings.Contains(got, "+ New Pane") {
		t.Fatalf("Y=2 should show + New Pane button, got %q", got)
	}
	if bg := u.a.screen.CellAt(1, 2).BG; bg != pal.SurfaceHi {
		t.Fatalf("unfocused + New Pane pill BG = %v, want SurfaceHi %v", bg, pal.SurfaceHi)
	}
	if got := strings.TrimSpace(rowText(3)); got != "" {
		t.Fatalf("Y=3 below + New Pane must be blank, got %q", got)
	}
	if got := rowText(4); !strings.Contains(got, "▾ PAGES") {
		t.Fatalf("Y=4 should show ▾ PAGES accordion header, got %q", got)
	}
	if got := rowText(5); !strings.Contains(got, "1 Focus") {
		t.Fatalf("Y=5 should start page list with 1 Focus, got %q", got)
	}

	// 3. Keyboard focus & activation on brand badge, compact toggle, and + New Pane.
	u.press("g", "\\", "g", "g")
	u.screen()
	if got := u.a.sideTabs.Row(); got != brandTarget {
		t.Fatalf("g g in left rail landed on %q, want %q", got, brandTarget)
	}
	u.press("j")
	u.screen()
	if got := u.a.sideTabs.Row(); got != foldTarget {
		t.Fatalf("j from brand landed on %q, want %q", got, foldTarget)
	}
	u.press("j")
	u.screen()
	if got := u.a.sideTabs.Row(); got != sideActionTarget("new_pane") {
		t.Fatalf("j from fold landed on %q, want %q", got, sideActionTarget("new_pane"))
	}
	if c := u.a.screen.CellAt(0, 2); c.Rune != '▌' || c.FG != pal.Focus || c.BG != pal.FocusBg {
		t.Fatalf("focused + New Pane cell (0,2) = %+v, want ▌ Focus on FocusBg", c)
	}
	// l motion crosses back to main stage without opening dialog or switching major mode.
	u.press("l")
	if u.a.sideTabsFocused() || u.a.ui.hasOverlay() || u.a.inputMode() != "normal" {
		t.Fatalf("l on + New Pane should return to stage cleanly: focused=%t overlay=%v mode=%q", u.a.sideTabsFocused(), u.a.ui.currentOverlay(), u.a.inputMode())
	}
	wantSpawnDialog := func(how string) {
		t.Helper()
		scr := u.screen()
		if u.a.ui.currentOverlay() != overlayForm || !strings.Contains(strings.ToLower(scr), "spawn agent pane") {
			t.Fatalf("%s did not open Spawn agent pane dialog: overlay=%v\n%s", how, u.a.ui.currentOverlay(), scr)
		}
		u.press("esc")
		if u.a.ui.hasOverlay() {
			u.press("esc")
		}
	}
	// enter opens pane.spawn dialog.
	u.press("g", "\\", "g", "g", "j", "j", "enter")
	wantSpawnDialog("enter on + New Pane")
	// space also opens pane.spawn dialog.
	u.press("g", "\\", "g", "g", "j", "j", "space")
	wantSpawnDialog("space on + New Pane")

	// 4. Mouse click on + New Pane opens pane.spawn dialog (expanded and folded).
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideActionTarget("new_pane"), -1))
	wantSpawnDialog("clicking + New Pane")
	// Click on brand bar opens About; click on fold icon folds rail.
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "badge", "about", -1))
	if u.a.ui.currentOverlay() != overlayAbout {
		t.Fatalf("clicking brand bar opened overlay=%v, want overlayAbout", u.a.ui.currentOverlay())
	}
	u.press("esc")
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, "fold", -1))
	u.wantWidth(foldedTabs)
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", sideZone, sideActionTarget("new_pane"), -1))
	wantSpawnDialog("clicking folded + button")
	u.press("g", "|") // unfold

	// 5. Non-unified mode still keeps Y=1 blank, + New Pane at Y=2, Y=3 blank, 1 Focus at Y=4.
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", false)
	u.screen()
	if got := strings.TrimSpace(rowText(1)); got != "" {
		t.Fatalf("non-unified Y=1 must be blank, got %q", got)
	}
	if got := rowText(2); !strings.Contains(got, "+ New Pane") {
		t.Fatalf("non-unified Y=2 should show + New Pane, got %q", got)
	}
	if got := strings.TrimSpace(rowText(3)); got != "" {
		t.Fatalf("non-unified Y=3 must be blank, got %q", got)
	}
	if got := rowText(4); !strings.Contains(got, "1 Focus") {
		t.Fatalf("non-unified Y=4 should show 1 Focus, got %q", got)
	}

	// 6. Opt-out ui.side_tabs_actions=false hides + New Pane while keeping Y=1 blank.
	u.set("setting", domain.SideNavPagesAccordionSetting, "value", true)
	u.set("setting", sideTabsActionsSetting, "value", false)
	u.screen()
	if got := strings.TrimSpace(rowText(1)); got != "" {
		t.Fatalf("opt-out Y=1 must remain blank, got %q", got)
	}
	if got := rowText(2); !strings.Contains(got, "▾ PAGES") {
		t.Fatalf("opt-out Y=2 should show ▾ PAGES, got %q", got)
	}
	if strings.Contains(u.side(w), "+ New Pane") {
		t.Fatalf("ui.side_tabs_actions=false should hide + New Pane:\n%s", u.side(w))
	}
}
