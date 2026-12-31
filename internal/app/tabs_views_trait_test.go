package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/custom"
	"ofam.dev/mabuchii/internal/page/sandbox"
)

func TestTabsAndViewsTraitsSeedActivateAndCycleUniformly(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// 1. Both trait modes seed enabled at priority 40 with data-driven when guards.
	for id, wantWhen := range map[string]string{
		"minor.trait.tabs":  "hasSubtabs==true",
		"minor.trait.views": "hasViews==true",
	} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: id})
		if err != nil {
			t.Fatalf("missing seeded trait mode %q: %v", id, err)
		}
		if !rec.BoolProp("enabled") {
			t.Errorf("trait mode %q must default to enabled=true", id)
		}
		if got := strings.TrimSpace(rec.StringProp("when")); got != wantWhen {
			t.Errorf("trait mode %q when=%q, want %q", id, got, wantWhen)
		}
	}

	// 2. minor.trait.tabs activates automatically on pages with cycles.Subtab and cycles both ways.
	for _, pg := range []pageID{pageConfig, pageSandbox, pageActivity, pageNoise, pageBranches, pageFlatBranches, pageTags, pageProject, pageReleaseTiming} {
		a.switchPage(pg)
		f := a.currentFacts()
		if f.Extra["hasSubtabs"] != "true" || !f.HasMinorMode("minor.trait.tabs") {
			t.Errorf("page %s: expected hasSubtabs=true + minor.trait.tabs, got extra=%v minors=%v", pg, f.Extra, f.MinorModes)
		}
		for _, tc := range []struct {
			key   string
			delta int
		}{{"tab", 1}, {"backtab", -1}} {
			a.keymap.Reset()
			m := a.keymap.Feed(tc.key, f)
			if !m.Matched || m.Binding.Mode != "minor.trait.tabs" || m.Binding.Action != "ui.subtab.cycle" {
				t.Errorf("page %s key %q resolved to %+v, want minor.trait.tabs -> ui.subtab.cycle", pg, tc.key, m)
			}
			if got := (domain.Record{Props: m.Binding.Args}).IntProp("delta"); got != tc.delta {
				t.Errorf("page %s key %q delta=%d, want %d", pg, tc.key, got, tc.delta)
			}
		}
	}

	// Config: tab moves Modes -> Bindings, backtab returns to Modes.
	a.switchPage(pageConfig)
	beforeCfg := a.currentFacts().FocusedKind
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	afterCfg := a.currentFacts().FocusedKind
	if afterCfg == beforeCfg {
		t.Fatalf("config tab did not advance from %q", beforeCfg)
	}
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	if got := a.currentFacts().FocusedKind; got != beforeCfg {
		t.Fatalf("config backtab went to %q, want %q", got, beforeCfg)
	}

	// Noise: tab advances, backtab returns.
	a.switchPage(pageNoise)
	hf, _ := a.hostedFacts()
	beforeNoise := hf.Extra["tab"]
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	hf, _ = a.hostedFacts()
	if hf.Extra["tab"] == beforeNoise {
		t.Fatalf("noise tab stayed at %q", beforeNoise)
	}
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	hf, _ = a.hostedFacts()
	if hf.Extra["tab"] != beforeNoise {
		t.Fatalf("noise backtab went to %q, want %q", hf.Extra["tab"], beforeNoise)
	}

	// Project Review: tab advances, backtab returns.
	a.switchPage(pageProject)
	hf, _ = a.hostedFacts()
	beforeProj := hf.Extra["tab"]
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	hf, _ = a.hostedFacts()
	if hf.Extra["tab"] == beforeProj {
		t.Fatalf("project_review tab stayed at %q", beforeProj)
	}
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	hf, _ = a.hostedFacts()
	if hf.Extra["tab"] != beforeProj {
		t.Fatalf("project_review backtab went to %q, want %q", hf.Extra["tab"], beforeProj)
	}

	// Sandbox (Key Boxes): tab/backtab cycle views; ]/[ cycle Key Boxes filters.
	a.switchPage(pageSandbox)
	if f := a.currentFacts(); !f.HasMinorMode("minor.trait.tabs") || !f.HasMinorMode("minor.trait.views") {
		t.Fatalf("sandbox browse expected both minor.trait.tabs and minor.trait.views, got %v", f.MinorModes)
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	if hf, _ := a.hostedFacts(); hf.Extra["keyboxGrid"] == "true" {
		t.Fatalf("sandbox tab did not leave Key Boxes grid")
	}
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	if hf, _ := a.hostedFacts(); hf.Extra["keyboxGrid"] != "true" {
		t.Fatalf("sandbox backtab did not return to Key Boxes grid")
	}
	a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	if !strings.Contains(a.ui.statusMsg, "Open") {
		t.Fatalf("sandbox ] status = %q, want filter -> Open", a.ui.statusMsg)
	}
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	if !strings.Contains(a.ui.statusMsg, "All Keys") {
		t.Fatalf("sandbox [ status = %q, want filter -> All Keys", a.ui.statusMsg)
	}

	// 3. minor.trait.views activates automatically on pages with cycles.View and cycles with ]/[.
	for _, pg := range []pageID{pageSandbox, pageAgentTasks, pageToday, pageWhatsNew, pageUndoTree} {
		a.switchPage(pg)
		f := a.currentFacts()
		if f.Extra["hasViews"] != "true" || !f.HasMinorMode("minor.trait.views") {
			t.Errorf("page %s: expected hasViews=true + minor.trait.views, got extra=%v minors=%v", pg, f.Extra, f.MinorModes)
		}
		for _, tc := range []struct {
			key   string
			delta int
		}{{"]", 1}, {"[", -1}} {
			a.keymap.Reset()
			m := a.keymap.Feed(tc.key, f)
			if !m.Matched || m.Binding.Mode != "minor.trait.views" || m.Binding.Action != "ui.view.cycle" {
				t.Errorf("page %s key %q resolved to %+v, want minor.trait.views -> ui.view.cycle", pg, tc.key, m)
			}
			if got := (domain.Record{Props: m.Binding.Args}).IntProp("delta"); got != tc.delta {
				t.Errorf("page %s key %q delta=%d, want %d", pg, tc.key, got, tc.delta)
			}
		}
	}

	// Today: ] switches view forward, [ switches back.
	a.switchPage(pageToday)
	hf, _ = a.hostedFacts()
	beforeToday := hf.Extra["todayView"]
	a.HandleKeyForTest(keymap.Key{Name: "]", Rune: ']'})
	hf, _ = a.hostedFacts()
	if hf.Extra["todayView"] == beforeToday {
		t.Fatalf("today ] did not change todayView from %q", beforeToday)
	}
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	hf, _ = a.hostedFacts()
	if hf.Extra["todayView"] != beforeToday {
		t.Fatalf("today [ went to %q, want %q", hf.Extra["todayView"], beforeToday)
	}

	// 4. Pages without Spec().Cycles (e.g. Feed) do NOT activate tabs or views traits.
	a.switchPage(pageFeed)
	if f := a.currentFacts(); f.HasMinorMode("minor.trait.tabs") || f.HasMinorMode("minor.trait.views") {
		t.Errorf("feed should not activate tabs/views traits, got %v", f.MinorModes)
	}
}

func TestTabsAndViewsTraitsRespectGuardsOverridesAndCaptureMode(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// 1. by_pane terminal copy mode `[` (minor.page.by_pane, priority 50) beats minor.trait.views (priority 40).
	byPaneTerminal := domain.Facts{
		Page:       "by_pane",
		MajorMode:  "normal",
		MinorModes: []string{"minor.page.by_pane", "minor.trait.views"},
		Extra:      map[string]string{"side": "terminal", "hasViews": "true"},
	}
	a.keymap.Reset()
	if m := a.keymap.Feed("[", byPaneTerminal); !m.Matched || m.Binding.Mode != "minor.page.by_pane" || m.Binding.Args["command"] != "drawer_copy" {
		t.Fatalf("by_pane side==terminal `[` = %+v, want minor.page.by_pane drawer_copy", m)
	}

	// 2. Sandbox in Capture mode must NOT set hasSubtabs/hasViews or activate either trait.
	a.switchPage(pageSandbox)
	a.tell(pageSandbox, sandbox.StartCapture())
	f := a.currentFacts()
	if f.Extra["hasSubtabs"] != "" || f.Extra["hasViews"] != "" {
		t.Fatalf("sandbox capturing must not set hasSubtabs/hasViews, got %v", f.Extra)
	}
	if f.HasMinorMode("minor.trait.tabs") || f.HasMinorMode("minor.trait.views") {
		t.Fatalf("sandbox capturing must not activate tabs/views traits, got %v", f.MinorModes)
	}

	// 3. Custom page with takesKeys=false must NOT set hasSubtabs or activate minor.trait.tabs.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: custom.KeysSetting}, "value", false); err != nil {
		t.Fatalf("disable %s: %v", custom.KeysSetting, err)
	}
	a.reloadCache()
	a.switchPage(pageCustom)
	f = a.currentFacts()
	if f.Extra["hasSubtabs"] != "" || f.HasMinorMode("minor.trait.tabs") {
		t.Fatalf("custom_page with takesKeys=false must not activate minor.trait.tabs, extra=%v minors=%v", f.Extra, f.MinorModes)
	}

	// 4. Overlays keep minor.trait.tabs / minor.trait.views out of active overlay facts.
	a.switchPage(pageConfig)
	a.HandleKeyForTest(keymap.Key{Name: "?", Rune: '?'})
	f = a.currentFacts()
	if !f.OverlayOpen || f.Extra["hasSubtabs"] != "" || f.HasMinorMode("minor.trait.tabs") {
		t.Fatalf("open overlay must not activate minor.trait.tabs: overlay=%v extra=%v minors=%v", f.OverlayOpen, f.Extra, f.MinorModes)
	}
}

func TestSplitTraitAndSubtabStragglersAreClashFree(t *testing.T) {
	a, _, _ := newFeedTestRig(t)

	// 1. All trait tab/backtab bindings (form, tabs, split) are pairwise disjoint under CanMeet.
	var tabTraits []keymap.Binding
	for _, b := range a.keymap.AllBindings() {
		if keymap.IsTraitMinorMode(b.Mode) && (b.Key == "tab" || b.Key == "backtab") {
			tabTraits = append(tabTraits, b)
		}
	}
	if len(tabTraits) != 6 {
		t.Fatalf("expected 6 trait tab/backtab bindings (form/tabs/split), got %d: %+v", len(tabTraits), tabTraits)
	}
	for i := range tabTraits {
		for j := i + 1; j < len(tabTraits); j++ {
			bi, bj := tabTraits[i], tabTraits[j]
			if bi.Key == bj.Key && bi.Mode != bj.Mode && keymap.CanMeet(bi, bj) {
				t.Errorf("trait tab/backtab clash: %s (%s %q) can meet %s (%s %q)", bi.ID, bi.Mode, bi.When, bj.ID, bj.Mode, bj.When)
			}
		}
	}

	// 2. Migrated unconditional subtab stragglers activate minor.trait.tabs and route tab/backtab via ui.subtab.cycle.
	for _, pg := range []pageID{
		pageAgentTasks, pageCoordination, pageDirty, pageFiles, pagePulls,
		pageQAReview, pageQuestions, pageRepos, pageWhatsNew, pageWorktrees, pageDashboard,
	} {
		a.switchPage(pg)
		f := a.currentFacts()
		if f.Extra["hasSubtabs"] != "true" || !f.HasMinorMode("minor.trait.tabs") {
			t.Errorf("page %s: expected hasSubtabs=true + minor.trait.tabs, got extra=%v minors=%v", pg, f.Extra, f.MinorModes)
		}
		if f.Extra["hasSplit"] != "" {
			t.Errorf("page %s: subtab page must not also set hasSplit, got extra=%v", pg, f.Extra)
		}
		for _, tc := range []struct {
			key   string
			delta int
		}{{"tab", 1}, {"backtab", -1}} {
			a.keymap.Reset()
			m := a.keymap.Feed(tc.key, f)
			if !m.Matched || m.Binding.Mode != "minor.trait.tabs" || m.Binding.Action != "ui.subtab.cycle" {
				t.Errorf("page %s key %q resolved to %+v, want minor.trait.tabs -> ui.subtab.cycle", pg, tc.key, m)
			}
			if got := (domain.Record{Props: m.Binding.Args}).IntProp("delta"); got != tc.delta {
				t.Errorf("page %s key %q delta=%d, want %d", pg, tc.key, got, tc.delta)
			}
		}
	}

	// 3. Work-tab pages (e.g. whatsnew) cycle their own subtab on tab/backtab without leaving the Work tab.
	a.switchPage(pageWhatsNew)
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	if got := a.ui.currentPage(); got != pageWhatsNew {
		t.Fatalf("whatsnew tab switched page to %s, want to stay on %s", got, pageWhatsNew)
	}

	// 4. Split-panel pages activate minor.trait.split with hasSplit==true and route tab/backtab via ui.split.cycle.
	for _, pg := range []pageID{pageAudio, pageSystem, pageUsage, pageData, pagePipelines} {
		a.switchPage(pg)
		f := a.currentFacts()
		if f.Extra["hasSplit"] != "true" || !f.HasMinorMode("minor.trait.split") {
			t.Errorf("page %s: expected hasSplit=true + minor.trait.split, got extra=%v minors=%v", pg, f.Extra, f.MinorModes)
		}
		for _, tc := range []struct {
			key   string
			delta int
		}{{"tab", 1}, {"backtab", -1}} {
			a.keymap.Reset()
			m := a.keymap.Feed(tc.key, f)
			if !m.Matched || m.Binding.Mode != "minor.trait.split" || m.Binding.Action != "ui.split.cycle" {
				t.Errorf("page %s key %q resolved to %+v, want minor.trait.split -> ui.split.cycle", pg, tc.key, m)
			}
			if got := (domain.Record{Props: m.Binding.Args}).IntProp("delta"); got != tc.delta {
				t.Errorf("page %s key %q delta=%d, want %d", pg, tc.key, got, tc.delta)
			}
		}
	}

	// Audio: tab switches side rows <-> parts, backtab returns.
	a.switchPage(pageAudio)
	hf, _ := a.hostedFacts()
	beforeAudio := hf.Extra["side"]
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	hf, _ = a.hostedFacts()
	if hf.Extra["side"] == beforeAudio {
		t.Fatalf("audio tab stayed on side=%q", beforeAudio)
	}
	a.HandleKeyForTest(keymap.Key{Name: "backtab"})
	hf, _ = a.hostedFacts()
	if hf.Extra["side"] != beforeAudio {
		t.Fatalf("audio backtab went to side=%q, want %q", hf.Extra["side"], beforeAudio)
	}
}

func TestGridAndTreeTraitsActivateAndDispatchUniformly(t *testing.T) {
	a, _, _ := newFeedTestRig(t)

	// 1. minor.trait.grid handles h/left/l/right/j/down/k/up across Sandbox Key Boxes, Project Review, and Focus welcome cards.
	gridKeys := map[string]string{
		"h": "grid_left", "left": "grid_left",
		"l": "grid_right", "right": "grid_right",
		"j": "grid_down", "down": "grid_down",
		"k": "grid_up", "up": "grid_up",
	}
	for _, pg := range []pageID{pageSandbox, pageProject} {
		a.switchPage(pg)
		f := a.currentFacts()
		if !f.HasMinorMode("minor.trait.grid") {
			t.Errorf("page %s missing minor.trait.grid: extra=%v minors=%v", pg, f.Extra, f.MinorModes)
		}
		for key, wantCmd := range gridKeys {
			a.keymap.Reset()
			m := a.keymap.Feed(key, f)
			if !m.Matched || m.Binding.Mode != "minor.trait.grid" || m.Binding.Action != pageCommandAction || m.Binding.Args["command"] != wantCmd {
				t.Errorf("page %s key %q resolved to %+v, want minor.trait.grid ui.page.command(%s)", pg, key, m, wantCmd)
			}
		}
	}

	// Sandbox non-grid views (e.g. actions) fall back to minor.page.sandbox group_next/group_prev on l/h.
	a.switchPage(pageSandbox)
	a.tell(pageSandbox, sandbox.OpenView("actions"))
	fAct := a.currentFacts()
	if fAct.HasMinorMode("minor.trait.grid") {
		t.Fatalf("sandbox actions view must not activate minor.trait.grid: %v", fAct.MinorModes)
	}
	if m := a.keymap.Feed("l", fAct); !m.Matched || m.Binding.Mode != "minor.page.sandbox" || m.Binding.Args["command"] != "group_next" {
		t.Fatalf("sandbox actions l = %+v, want minor.page.sandbox group_next", m)
	}

	// Focus welcome cards: k on top row (filterBarAbove==true) yields cleanly to minor.page.focus;
	// k on bottom row (welcomeBottom==true) and j/h/l route through minor.trait.grid.
	topWelcome := domain.Facts{
		Page: "focus", MajorMode: "normal",
		Extra: map[string]string{"welcome": "true", "filterBarAbove": "true"},
	}
	topWelcome.MinorModes = a.ui.minorModesForFacts(topWelcome)
	if m := a.keymap.Feed("k", topWelcome); !m.Matched || m.Binding.Mode != "minor.page.focus" || m.Binding.Args["command"] != "focus_filter_bar" {
		t.Fatalf("focus welcome top row k = %+v, want minor.page.focus focus_filter_bar", m)
	}
	bottomWelcome := domain.Facts{
		Page: "focus", MajorMode: "normal",
		Extra: map[string]string{"welcome": "true", "welcomeBottom": "true"},
	}
	bottomWelcome.MinorModes = a.ui.minorModesForFacts(bottomWelcome)
	if m := a.keymap.Feed("k", bottomWelcome); !m.Matched || m.Binding.Mode != "minor.trait.grid" || m.Binding.Args["command"] != "grid_up" {
		t.Fatalf("focus welcome bottom row k = %+v, want minor.trait.grid grid_up", m)
	}

	// 2. minor.trait.tree handles z a / z c / z o / z M / z R via ui.tree.fold on Tasks, Checklists, and Lanes.
	treeChords := map[string]string{
		"a": "toggle",
		"c": "collapse",
		"o": "expand",
		"M": "collapse_all",
		"R": "expand_all",
	}
	for _, pg := range []pageID{pageTasks, pageChecklists, pageLanes} {
		a.switchPage(pg)
		f := a.currentFacts()
		if !f.HasMinorMode("minor.trait.tree") {
			t.Errorf("page %s missing minor.trait.tree: %v", pg, f.MinorModes)
		}
		for second, wantState := range treeChords {
			a.keymap.Reset()
			p1 := a.keymap.Feed("z", f)
			if !p1.Pending {
				t.Errorf("page %s key z: expected pending chord, got %+v", pg, p1)
				continue
			}
			m := a.keymap.Feed(second, f)
			if !m.Matched || m.Binding.Mode != "minor.trait.tree" || m.Binding.Action != "ui.tree.fold" || m.Binding.Args["state"] != wantState {
				t.Errorf("page %s chord 'z %s' = %+v, want minor.trait.tree ui.tree.fold(%s)", pg, second, m, wantState)
			}
		}
	}
}
