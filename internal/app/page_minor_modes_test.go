package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/page/sandbox/basekeys"
	"ofam.dev/mabuchii/internal/store"
)

func TestPageMinorModesActivatePerPageWithoutLeaking(t *testing.T) {
	a, _, _ := newFeedTestRig(t)

	canonical := []pageID{
		pageFocus, pageByPane, pageFeed, pageTasks, pageChecklists,
		pagePipelines, pageLanes, pageQueues, pageReleases, pageQuestions,
		pageAgents, pageFiles, pageConfig, pageSandbox, pageBranches,
		pageFlatBranches, pageToday, pagePulls, pageTopics, pageWhatsNew,
		pagePrompts, pageData, pageNouns, pageSystem, pageHelpers,
		pageMyQuestions, pageNoise, pageActivity, pageReplay, pageSchedules,
		pageCoordination, pageAudio, pageProject, pageShow, pageAgentTasks,
	}
	for _, pg := range canonical {
		a.ui.page = pg
		a.refreshCacheIfNeeded()
		f := a.currentFacts()
		want := "minor.page." + string(pg)
		if !f.HasMinorMode(want) {
			t.Errorf("page %s: expected active minor mode %q, got %v", pg, want, f.MinorModes)
		}
		for _, mm := range f.MinorModes {
			if owner, ok := keymap.PageMinorModeOwner(mm); ok && owner != string(pg) {
				t.Errorf("page %s: leaked foreign page minor mode %q (got %v)", pg, mm, f.MinorModes)
			}
		}
	}
}

func TestMigratedPageBindingsWorkAndStayOutOfBaseKeymap(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	ctx := context.Background()

	// 1. Migrated page-scoped bindings must NOT appear in Base Bindings (0 Minor).
	recs, err := st.List(ctx, domain.Query{Kind: "binding"})
	if err != nil {
		t.Fatalf("list bindings: %v", err)
	}
	var allAudit []audit.Binding
	for _, rec := range recs {
		allAudit = append(allAudit, audit.Binding{
			ID: rec.ID, Key: rec.StringProp("key"), Mode: rec.StringProp("mode"),
			Action: rec.StringProp("action"), When: rec.StringProp("when"),
			Enabled: rec.BoolProp("enabled"), Builtin: rec.BoolProp("builtin"),
			Priority: rec.IntProp("priority"),
		})
	}
	base := basekeys.BaseBindings(allAudit)
	for _, migratedID := range []string{
		"bind.feed.empty.pick_task",
		"bind.tasks.hub_overview",
		"bind.tasks.list_open",
		"spec.task.hub_compose",
		"spec.task.hub_cycle_today_view",
		"spec.feed.expand_all",
		"spec.pane.switch_workspace",
		"spec.ui.branches.copy_command",
		"spec.view.use",
		"spec.record.toggle_off_limits",
	} {
		if slices.ContainsFunc(base, func(b audit.Binding) bool { return b.ID == migratedID }) {
			t.Errorf("migrated binding %q must be absent from Base Bindings (0 minor)", migratedID)
		}
	}

	// 2. Migrated bindings resolve identically on their page and do NOT fire on other pages.
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()
	if m := a.keymap.Feed("m", a.currentFacts()); !m.Matched || m.Binding.Action != "task.hub_compose" || m.Binding.Mode != "minor.page.tasks" {
		t.Fatalf("m on tasks = %+v, want task.hub_compose in minor.page.tasks", m)
	}
	if m := a.keymap.Feed("alt+y", a.currentFacts()); !m.Matched || m.Binding.Action != "task.hub_cycle_today_view" {
		t.Fatalf("alt+y on tasks = %+v, want task.hub_cycle_today_view", m)
	}

	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()
	if m := a.keymap.Feed("E", a.currentFacts()); !m.Matched || m.Binding.Action != "feed.expand_all" || m.Binding.Mode != "minor.page.feed" {
		t.Fatalf("E on feed = %+v, want feed.expand_all in minor.page.feed", m)
	}
	if m := a.keymap.Feed("alt+y", a.currentFacts()); m.Matched && m.Binding.Action == "task.hub_cycle_today_view" {
		t.Fatalf("alt+y from minor.page.tasks leaked onto feed: %+v", m)
	}

	// 3. Existing-DB migration: legacy builtin `mode: "normal"` moves to `minor.page.*`.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "binding", ID: "spec.task.hub_compose"}, map[string]any{"mode": "normal", "priority": 10}); err != nil {
		t.Fatalf("patch legacy binding: %v", err)
	}
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("SeedDefaults migration: %v", err)
	}
	got, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "spec.task.hub_compose"})
	if err != nil || got.StringProp("mode") != "minor.page.tasks" {
		t.Fatalf("legacy builtin binding did not migrate to minor.page.tasks: mode=%q err=%v", got.StringProp("mode"), err)
	}
}

func TestPageMinorModeOverridesAndDisablesHostedPageKeys(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// By pane is a hosted page with hardcoded Spec().Keys for `o` ("topics") and `f` ("mine").
	a.ui.page = pageByPane
	a.reloadCache()
	if _, ok := a.hosted.key(pageByPane, "o", "normal", nil); !ok {
		t.Fatalf("expected pageByPane to keep hardcoded Spec().Keys for `o`")
	}

	// 1. Enabled store override in minor.page.by_pane takes precedence over Spec().Keys (`o` -> ui.help.open).
	if _, err := st.Upsert(ctx, "binding", "sandbox.minor.page.by_pane.o", map[string]any{
		"key": "o", "mode": "minor.page.by_pane", "action": "ui.help.open",
		"label": "custom help", "enabled": true, "builtin": false, "priority": 100,
	}); err != nil {
		t.Fatalf("upsert override: %v", err)
	}
	a.reloadCache()

	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if a.ui.currentOverlay() != overlayHelp {
		t.Fatalf("expected minor.page.by_pane override on `o` to open Help over KeysFirst Spec().Keys, overlay=%q", a.ui.currentOverlay())
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	// 2. Disabled store binding in minor.page.by_pane (`enabled: false`) suppresses Spec().Keys (`f`).
	beforeFacts, _ := a.hostedFacts()
	if _, err := st.Upsert(ctx, "binding", "sandbox.minor.page.by_pane.f", map[string]any{
		"key": "f", "mode": "minor.page.by_pane", "action": "page.mine",
		"label": "disabled mine", "enabled": false, "builtin": false, "priority": 100,
	}); err != nil {
		t.Fatalf("upsert disable: %v", err)
	}
	a.reloadCache()
	if got := a.pageMinorOverride(pageByPane, "f", a.baseFacts); got != pageMinorDisabled {
		t.Fatalf("pageMinorOverride(by_pane, f) = %v, want pageMinorDisabled", got)
	}
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	afterFacts, _ := a.hostedFacts()
	if afterFacts.Extra["mine"] != beforeFacts.Extra["mine"] {
		t.Fatalf("disabled minor.page.by_pane key `f` still fired Spec().Keys: before=%v after=%v", beforeFacts.Extra, afterFacts.Extra)
	}
	// Disabled Spec().Keys entry must also be omitted from `?` Help THIS PAGE.
	for _, b := range a.activePageHelpBindings(a.currentFacts()) {
		if b.Key == "f" {
			t.Errorf("disabled page key `f` should not appear in activePageHelpBindings")
		}
	}
}

// With `?` Help or `;` Actions open, the page's own minor mode is off in the facts. Both must
// still name the keys of the page below, custom ones and guarded ones included.
func TestCustomPageMinorBindingsShowInHelpAndActions(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	a.ui.page = pageByPane
	for key, props := range map[string]map[string]any{
		"o":      {"action": "ui.help.open"}, // overrides a key of Spec().Keys
		"f":      {"action": "record.edit", "when": "!overlayOpen && majorMode==normal"},
		"ctrl+9": {"action": "feed.expand_all"}, // the page has no such key
	} {
		props["key"], props["mode"], props["label"] = key, "minor.page.by_pane", "custom "+key
		props["enabled"], props["builtin"], props["priority"] = true, false, 100
		if _, err := st.Upsert(ctx, "binding", "sandbox.minor.page.by_pane."+key, props); err != nil {
			t.Fatalf("upsert %s: %v", key, err)
		}
	}
	a.reloadCache()

	a.HandleKeyForTest(keymap.Key{Name: "?", Rune: '?'})
	facts := a.currentFacts()
	if a.ui.currentOverlay() != overlayHelp || !facts.OverlayOpen {
		t.Fatalf("Help is not open: overlay=%q", a.ui.currentOverlay())
	}
	want := map[string]string{"o": "ui.help.open", "f": "record.edit", "ctrl+9": "feed.expand_all"}
	got := map[string][]string{}
	for _, e := range a.helpEntries(facts) {
		if e.scope == keymap.ScopePage && want[e.binding.Key] != "" {
			got[e.binding.Key] = append(got[e.binding.Key], e.binding.Action)
		}
	}
	for key, action := range want {
		if !slices.Equal(got[key], []string{action}) {
			t.Errorf("THIS PAGE of Help has %v on %q, want only %s", got[key], key, action)
		}
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	a.HandleKeyForTest(keymap.Key{Name: ";", Rune: ';'})
	facts = a.currentFacts()
	if a.ui.currentOverlay() != overlayActions || !facts.OverlayOpen {
		t.Fatalf("Actions is not open: overlay=%q", a.ui.currentOverlay())
	}
	if key := a.liveActionKeys(facts)["feed.expand_all"]; key != "ctrl+9" {
		t.Errorf("Actions names %q for feed.expand_all, want the page's custom ctrl+9", key)
	}
}

func TestPageMinorModesOptOutSetting(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// Opt-out: ui.page_minor_modes=false hides minor.page.* from MinorModes while
	// keeping built-in migrated page bindings working.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.PageMinorModesSetting}, "value", false); err != nil {
		t.Fatalf("disable ui.page_minor_modes: %v", err)
	}
	a.reloadCache()
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	f := a.currentFacts()
	if f.HasMinorMode("minor.page.tasks") {
		t.Fatalf("with ui.page_minor_modes=false, MinorModes must not contain minor.page.tasks: %v", f.MinorModes)
	}
	if m := a.keymap.Feed("m", f); !m.Matched || m.Binding.Action != "task.hub_compose" {
		t.Fatalf("built-in migrated page binding `m` must still work when ui.page_minor_modes=false, got %+v", m)
	}

	// Re-enable setting, then explicitly disable mode:minor.page.tasks -> turns off minor.page.tasks cleanly.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.PageMinorModesSetting}, "value", true); err != nil {
		t.Fatalf("re-enable ui.page_minor_modes: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "mode", ID: "minor.page.tasks"}, "enabled", false); err != nil {
		t.Fatalf("disable mode minor.page.tasks: %v", err)
	}
	a.reloadCache()
	f = a.currentFacts()
	if f.HasMinorMode("minor.page.tasks") {
		t.Fatalf("disabled mode:minor.page.tasks must not appear in MinorModes: %v", f.MinorModes)
	}
	if m := a.keymap.Feed("m", f); m.Matched && m.Binding.Action == "task.hub_compose" {
		t.Fatalf("disabled mode:minor.page.tasks must not fire task.hub_compose: %+v", m)
	}
}

func TestMotionKeysInPageMinorModesAndPageHostNeverSwitchMajorMode(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	p := m.add("pane-motion", "Motion Worker", "", "running")
	_, _ = st.Create(ctx, "pane", p.ID, map[string]any{"title": p.Title, "harness": "claude", "runStatus": "running"})
	_, _ = st.Create(ctx, "task", "tk-motion", map[string]any{"title": "Motion Task", "status": "todo"})
	a.reloadCache()

	motionKeys := []string{"h", "j", "k", "l", "left", "right", "up", "down", "G", "ctrl+d", "ctrl+u", "pgup", "pgdn", "{", "}"}
	for _, pg := range []pageID{pageByPane, pageTasks, pageFeed, pageAgents, pageBranches, pageFocus} {
		a.ui.page = pg
		a.ui.detachTerminal()
		a.refreshCacheIfNeeded()
		for _, kName := range motionKeys {
			a.HandleKeyForTest(keymap.Key{Name: kName})
			if mode := a.inputMode(); mode != "normal" {
				t.Errorf("page %s: motion key %q switched major mode from normal to %q", pg, kName, mode)
				a.ui.detachTerminal()
				a.ui.setInsert(false)
			}
		}
	}

	// Verify no minor.page.* catalog binding maps a motion key to an attach/edit/insert/terminal action.
	motionSet := map[string]bool{"h": true, "j": true, "k": true, "l": true, "left": true, "right": true, "up": true, "down": true, "g g": true, "G": true, "ctrl+d": true, "ctrl+u": true, "pgup": true, "pgdn": true, "{": true, "}": true}
	for _, b := range keymap.NewResolver(catalog.NewDefault(), nil).AllBindings() {
		if !keymap.IsPageMinorMode(b.Mode) || !motionSet[b.Key] {
			continue
		}
		act := strings.ToLower(b.Action)
		if strings.Contains(act, "attach") || strings.Contains(act, "edit") || strings.Contains(act, "insert") || strings.Contains(act, "terminal") || strings.Contains(act, "compose") {
			t.Errorf("minor.page binding %s (%s) maps motion key %q to major-mode-switching action %q", b.ID, b.Mode, b.Key, b.Action)
		}
	}
}

func TestSubPageMinorModesActivateByRegionAndShadowParent(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SideNavPagesAccordionSetting}, "value", false); err != nil {
		t.Fatalf("disable unified side nav: %v", err)
	}
	a.reloadCache()

	// Data page: starts on nouns sidebar -> minor.page.data.nouns active; tab switches to table -> minor.page.data.table active.
	a.switchPage(pageData)
	f := a.currentFacts()
	if !f.HasMinorMode("minor.page.data") || !f.HasMinorMode("minor.page.data.nouns") || f.HasMinorMode("minor.page.data.table") {
		t.Fatalf("data nouns facts minor modes = %v, want minor.page.data + minor.page.data.nouns only", f.MinorModes)
	}
	if m := a.keymap.Feed("tab", f); !m.Matched || m.Binding.Mode != "minor.page.data.nouns" || m.Binding.ID != "bind.data.to_table" {
		t.Fatalf("tab on data nouns = %+v, want bind.data.to_table in minor.page.data.nouns", m)
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	f = a.currentFacts()
	if !f.HasMinorMode("minor.page.data") || !f.HasMinorMode("minor.page.data.table") || f.HasMinorMode("minor.page.data.nouns") {
		t.Fatalf("data table facts minor modes = %v, want minor.page.data + minor.page.data.table only", f.MinorModes)
	}
	if m := a.keymap.Feed("W", f); !m.Matched || m.Binding.Mode != "minor.page.data.table" || m.Binding.ID != "bind.data.all_columns" {
		t.Fatalf("W on data table = %+v, want bind.data.all_columns in minor.page.data.table", m)
	}
	if m := a.keymap.Feed("tab", f); !m.Matched || m.Binding.Mode != "minor.page.data.table" || m.Binding.ID != "bind.data.to_nouns" {
		t.Fatalf("tab on data table = %+v, want bind.data.to_nouns in minor.page.data.table", m)
	}
	a.HandleKeyForTest(keymap.Key{Name: "tab"})
	if f := a.currentFacts(); !f.HasMinorMode("minor.page.data.nouns") || f.HasMinorMode("minor.page.data.table") {
		t.Fatalf("after tab from table, minor modes = %v, want minor.page.data.nouns", f.MinorModes)
	}

	// Disabling parent minor.page.data also suppresses its sub-page modes.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "mode", ID: "minor.page.data"}, "enabled", false); err != nil {
		t.Fatalf("disable minor.page.data: %v", err)
	}
	a.reloadCache()
	if f := a.currentFacts(); f.HasMinorMode("minor.page.data.nouns") || f.HasMinorMode("minor.page.data.table") {
		t.Fatalf("disabled parent minor.page.data must suppress sub-modes: %v", f.MinorModes)
	}
}

func TestTraitMinorModesSeedActivateAndYieldCleanly(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// 1. All four reusable component/trait minor modes seed with enabled=true.
	for _, id := range []string{
		"minor.trait.filter_bar",
		"minor.trait.split",
		"minor.trait.tree",
		"minor.trait.grid",
	} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "mode", ID: id})
		if err != nil {
			t.Fatalf("missing seeded trait mode %q: %v", id, err)
		}
		if !rec.BoolProp("enabled") {
			t.Errorf("trait mode %q must default to enabled=true", id)
		}
		if strings.TrimSpace(rec.StringProp("when")) == "" {
			t.Errorf("trait mode %q must declare a data-driven when guard", id)
		}
	}

	// 2. minor.trait.tree activates on tasks and checklists, and stays off on feed.
	a.switchPage(pageTasks)
	if f := a.currentFacts(); !f.HasMinorMode("minor.trait.tree") {
		t.Errorf("tasks page missing minor.trait.tree: %v", f.MinorModes)
	}
	a.switchPage(pageChecklists)
	if f := a.currentFacts(); !f.HasMinorMode("minor.trait.tree") || !f.HasMinorMode("minor.trait.split") {
		t.Errorf("checklists page expected minor.trait.tree + minor.trait.split, got %v", f.MinorModes)
	}
	a.switchPage(pageFeed)
	if f := a.currentFacts(); f.HasMinorMode("minor.trait.tree") || f.HasMinorMode("minor.trait.split") || f.HasMinorMode("minor.trait.grid") || f.HasMinorMode("minor.trait.filter_bar") {
		t.Errorf("idle feed page should not activate trait modes, got %v", f.MinorModes)
	}

	// 3. minor.trait.split activates on Data Explorer (focus==nouns/table).
	a.switchPage(pageData)
	if f := a.currentFacts(); !f.HasMinorMode("minor.trait.split") {
		t.Errorf("data page missing minor.trait.split: %v", f.MinorModes)
	}

	// 4. minor.trait.filter_bar activates truthfully when filtering is active.
	filterFacts := a.ui.minorModesForFacts(domain.Facts{Page: "feed", MajorMode: "normal", Filtering: true})
	if !slices.Contains(filterFacts, "minor.trait.filter_bar") {
		t.Errorf("filtering=true missing minor.trait.filter_bar: %v", filterFacts)
	}

	// 5. minor.trait.grid activates truthfully on 2D grid facts (keyboxGrid / projectBoard / welcome).
	gridFacts := a.ui.minorModesForFacts(domain.Facts{Page: "sandbox", MajorMode: "normal", Extra: map[string]string{"keyboxGrid": "true"}})
	if !slices.Contains(gridFacts, "minor.trait.grid") {
		t.Errorf("keyboxGrid=true missing minor.trait.grid: %v", gridFacts)
	}

	// 6. Trait modes stay isolated from overlays and live PTY.
	overlayFacts := a.ui.minorModesForFacts(domain.Facts{Page: "tasks", MajorMode: "picker", OverlayOpen: true, OverlayKind: "help", Filtering: true})
	for _, mm := range overlayFacts {
		if keymap.IsTraitMinorMode(mm) {
			t.Errorf("trait mode %q leaked into overlay: %v", mm, overlayFacts)
		}
	}
	liveFacts := a.ui.minorModesForFacts(domain.Facts{Page: "tasks", MajorMode: "terminal", LiveAttach: true})
	for _, mm := range liveFacts {
		if keymap.IsTraitMinorMode(mm) {
			t.Errorf("trait mode %q leaked into live terminal: %v", mm, liveFacts)
		}
	}

	// 7. Live key resolution: a binding in minor.trait.tree beats global normal and yields cleanly to minor.page.tasks.
	if _, err := st.Upsert(ctx, "binding", "test.trait.tree.f11", map[string]any{
		"key": "f11", "mode": "minor.trait.tree", "action": "ui.help.open",
		"label": "trait help", "enabled": true, "builtin": true, "priority": 40,
	}); err != nil {
		t.Fatalf("upsert trait binding: %v", err)
	}
	if _, err := st.Upsert(ctx, "binding", "test.global.f11", map[string]any{
		"key": "f11", "mode": "normal", "action": "app.about",
		"label": "global about", "enabled": true, "builtin": true, "priority": 10,
	}); err != nil {
		t.Fatalf("upsert global binding: %v", err)
	}
	a.reloadCache()
	a.switchPage(pageTasks)
	if m := a.keymap.Feed("f11", a.currentFacts()); !m.Matched || m.Binding.Mode != "minor.trait.tree" || m.Binding.Action != "ui.help.open" {
		t.Fatalf("f11 on tasks = %+v, want minor.trait.tree -> ui.help.open", m)
	}
	// Adding a page binding on f11 shadows minor.trait.tree cleanly.
	if _, err := st.Upsert(ctx, "binding", "test.page.tasks.f11", map[string]any{
		"key": "f11", "mode": "minor.page.tasks", "action": "task.hub_compose",
		"label": "page compose", "enabled": true, "builtin": true, "priority": 50,
	}); err != nil {
		t.Fatalf("upsert page binding: %v", err)
	}
	a.reloadCache()
	if m := a.keymap.Feed("f11", a.currentFacts()); !m.Matched || m.Binding.Mode != "minor.page.tasks" || m.Binding.Action != "task.hub_compose" {
		t.Fatalf("f11 on tasks with page override = %+v, want minor.page.tasks -> task.hub_compose", m)
	}

	// 8. Disabling a trait mode record cleanly turns it off.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "mode", ID: "minor.trait.tree"}, "enabled", false); err != nil {
		t.Fatalf("disable minor.trait.tree: %v", err)
	}
	a.reloadCache()
	a.switchPage(pageTasks)
	if f := a.currentFacts(); f.HasMinorMode("minor.trait.tree") {
		t.Errorf("disabled minor.trait.tree still active: %v", f.MinorModes)
	}
}

func TestWave2CAgentsAndSmallPagesMinorBindings(t *testing.T) {
	a, _, _ := newFeedTestRig(t)

	check := func(name, page, key string, extra map[string]string, focusedKind, wantMode, wantCmd string) {
		t.Helper()
		f := domain.Facts{
			Page:        page,
			MajorMode:   "normal",
			FocusedKind: focusedKind,
			HasFocus:    focusedKind != "",
			Extra:       extra,
		}
		f.MinorModes = a.ui.minorModesForFacts(f)
		a.keymap.Reset()
		m := a.keymap.Feed(key, f)
		if !m.Matched || m.Binding.Mode != wantMode || m.Binding.Action != pageCommandAction {
			t.Fatalf("%s (%s %q): got matched=%v mode=%q action=%q, want mode=%q action=%q",
				name, page, key, m.Matched, m.Binding.Mode, m.Binding.Action, wantMode, pageCommandAction)
		}
		if got := domain.FormatValue(m.Binding.Args["command"]); got != wantCmd {
			t.Fatalf("%s (%s %q): command=%q, want %q", name, page, key, got, wantCmd)
		}
	}

	// Agents classic + nested nav bindings.
	check("agents empty enter", "agents", "enter", map[string]string{"focus": "terminals", "emptySlot": "true"}, "", "minor.page.agents", "spawn_terminal")
	check("agents pane swap", "agents", "<", map[string]string{"focus": "terminals"}, "pane", "minor.page.agents", "pane_swap_prev")
	check("agents pipeline stage", "agents", "<", map[string]string{"focus": "terminals", "pipelineSlot": "true"}, "pane", "minor.page.agents", "stage_prev")
	check("agents swap alt+l", "agents", "alt+l", map[string]string{"focus": "terminals"}, "pane", "minor.page.agents", "pane_swap_next")
	check("agents side dock", "agents", "D", map[string]string{"focus": "terminals"}, "pane", "minor.page.agents", "toggle_side_dock")
	check("agents dock scope", "agents", "alt+d", map[string]string{"focus": "terminals"}, "pane", "minor.page.agents", "toggle_side_dock_scope")
	check("agents noise free", "agents", "N", map[string]string{"focus": "terminals"}, "pane", "minor.page.agents", "toggle_noise_free")
	check("agents noise scroll", "agents", "J", map[string]string{"focus": "terminals", "noiseFree": "true"}, "pane", "minor.page.agents", "noise_free_scroll_down")
	check("agents nested tab", "agents", "tab", map[string]string{"nestedNav": "true"}, "pane", "minor.page.agents", "stage_tab_next")
	check("agents nested left", "agents", "h", map[string]string{"nestedNav": "true", "canLeft": "true"}, "pane", "minor.page.agents", "nested_left")
	check("agents nested right", "agents", "l", map[string]string{"nestedNav": "true", "nestedFocus": "nav"}, "pane", "minor.page.agents", "nested_right")
	check("agents nested down", "agents", "j", map[string]string{"nestedNav": "true", "nestedFocus": "tabbar"}, "pane", "minor.page.agents", "nested_down")
	check("agents nested up", "agents", "k", map[string]string{"nestedNav": "true", "nestedFocus": "stage", "stageAtTop": "true"}, "pane", "minor.page.agents", "nested_up")
	check("agents overview scroll", "agents", "K", map[string]string{"nestedNav": "true", "nestedFocus": "stage", "stageTab": "overview"}, "pane", "minor.page.agents", "overview_up")

	// Small pages migrated to minor.page.* (including w/b and normal-shadowing keys).
	check("sandbox b rebind", "sandbox", "b", map[string]string{"sandboxMode": "browse"}, "", "minor.page.sandbox", "rebind")
	check("qareview edit", "qa_review", "e", nil, "qa_item", "minor.page.qa_review", "edit")
	check("qareview create", "qa_review", "n", nil, "qa_item", "minor.page.qa_review", "create")
	check("qareview delete", "qa_review", "d", nil, "qa_item", "minor.page.qa_review", "delete")
	check("prompts new", "prompts", "n", nil, "prompt", "minor.page.prompts", "create")
	check("prompts edit", "prompts", "e", nil, "prompt", "minor.page.prompts", "edit")
	check("pages pin", "pages", "p", nil, "page", "minor.page.pages", "pin")
	check("pages down", "pages", "j", nil, "page", "minor.page.pages", "down")
	check("whatsnew works", "whatsnew", "w", nil, "change", "minor.page.whatsnew", "works")
	check("whatsnew broken", "whatsnew", "b", nil, "change", "minor.page.whatsnew", "broken")
	check("whatsnew new", "whatsnew", "u", nil, "change", "minor.page.whatsnew", "new")
	check("branches w", "branches", "w", map[string]string{"graph": "true"}, "worktree", "minor.page.branches", "next large")
	check("branches b", "branches", "b", map[string]string{"graph": "true"}, "worktree", "minor.page.branches", "last large")
	check("flat_branches L", "flat_branches", "L", nil, "worktree", "minor.page.flat_branches", "set_filter")
	check("flat_branches d", "flat_branches", "d", nil, "worktree", "minor.page.flat_branches", "only_reads")
	check("worktrees d", "worktrees", "d", nil, "worktree", "minor.page.worktrees", "only_reads")
	check("repos d", "repos", "d", nil, "repo", "minor.page.repos", "only_reads")
	check("nouns w", "nouns", "w", nil, "noun", "minor.page.nouns", "add_wish")
	check("nouns b", "nouns", "b", map[string]string{"side": "content", "stop": "actions"}, "binding", "minor.page.nouns", "rebind")
	check("release w", "release", "w", map[string]string{"on": "change"}, "change", "minor.page.release", "works")
	check("release b give_back", "release", "b", map[string]string{"on": "branch", "back": "true"}, "", "minor.page.release", "give_back")
	check("queues b", "queues", "b", map[string]string{"on": "queue_entry"}, "queue_entry", "minor.page.queues", "give_back")
	check("audio b", "audio", "b", map[string]string{"part": "media"}, "", "minor.page.audio", "media_prev")
	check("undo_tree b", "undo_tree", "b", map[string]string{"graph": "true"}, "task", "minor.page.undo_tree", "last large")
	check("project b", "project_review", "b", map[string]string{"focusedDir": "true"}, "dir", "minor.page.project_review", "toggle_dir")
	check("project C", "project_review", "C", map[string]string{"focusedDir": "true"}, "dir", "minor.page.project_review", "set_cwd")
}
