package app

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/store"
)

func TestContextualSettingsScopesPerPageAndIncludesGlobalUI(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// Add a custom user-tagged setting for tasks to verify data-driven tag/page scoping.
	_, err = st.Create(ctx, "setting", "custom.my_task_flag", map[string]any{
		"title":       "Custom Task Flag",
		"value":       true,
		"valueType":   "bool",
		"tags":        []string{"tasks"},
		"description": "User-tagged task setting",
	})
	if err != nil {
		t.Fatalf("create custom setting: %v", err)
	}

	all, err := st.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	if err != nil {
		t.Fatalf("list settings: %v", err)
	}

	// Tasks page: includes ui.tasks_*, task.cascade_done, custom tagged setting, and global ui.theme,
	// while excluding unrelated other-page settings like ui.feed_layout and ui.questions_grouped!
	scoped, total := contextualSettingsForPage(all, "tasks", "task", false)
	if total != len(all) {
		t.Fatalf("total = %d, want %d", total, len(all))
	}
	ids := make([]string, len(scoped))
	for i, cs := range scoped {
		ids[i] = cs.Record.ID
	}
	for _, want := range []string{"custom.my_task_flag", "ui.tasks_hub_split", "task.cascade_done", "ui.theme"} {
		if !slices.Contains(ids, want) {
			t.Fatalf("tasks contextual settings missing %q; got %v", want, ids)
		}
	}
	for _, forbid := range []string{"ui.feed_layout", "ui.questions_grouped", "ui.data_tree_default"} {
		if slices.Contains(ids, forbid) {
			t.Fatalf("tasks contextual settings should not include other-page setting %q by default", forbid)
		}
	}
	// Page-specific settings must appear before global ui.* settings!
	if slices.Index(ids, "ui.tasks_hub_split") > slices.Index(ids, "ui.theme") {
		t.Fatalf("page-specific setting ui.tasks_hub_split should rank ahead of global ui.theme: %v", ids)
	}

	// Data page: includes ui.data_tree_default and excludes ui.tasks_hub_split.
	dataScoped, _ := contextualSettingsForPage(all, "data", "", false)
	dataIDs := make([]string, len(dataScoped))
	for i, cs := range dataScoped {
		dataIDs[i] = cs.Record.ID
	}
	if !slices.Contains(dataIDs, "ui.data_tree_default") {
		t.Fatalf("data contextual settings missing ui.data_tree_default; got %v", dataIDs)
	}
	if slices.Contains(dataIDs, "ui.tasks_hub_split") {
		t.Fatalf("data contextual settings should not include ui.tasks_hub_split")
	}

	// Feed page: includes ui.feed_layout and feed.hide_exited_panes.
	feedScoped, _ := contextualSettingsForPage(all, "feed", "", false)
	feedIDs := make([]string, len(feedScoped))
	for i, cs := range feedScoped {
		feedIDs[i] = cs.Record.ID
	}
	for _, want := range []string{"ui.feed_layout", "feed.hide_exited_panes"} {
		if !slices.Contains(feedIDs, want) {
			t.Fatalf("feed contextual settings missing %q; got %v", want, feedIDs)
		}
	}

	// Questions page: includes ui.questions_grouped.
	qScoped, _ := contextualSettingsForPage(all, "questions", "", false)
	qIDs := make([]string, len(qScoped))
	for i, cs := range qScoped {
		qIDs[i] = cs.Record.ID
	}
	if !slices.Contains(qIDs, "ui.questions_grouped") {
		t.Fatalf("questions contextual settings missing ui.questions_grouped; got %v", qIDs)
	}

	// showAll=true returns every setting while keeping current page settings first.
	allScoped, _ := contextualSettingsForPage(all, "tasks", "task", true)
	if len(allScoped) != len(all) {
		t.Fatalf("showAll expected %d settings, got %d", len(all), len(allScoped))
	}
}

func TestContextualSettingsModalToggleBoolEditFormAndShowAll(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	a := newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// Open contextual settings modal for Tasks.
	a.openContextualSettingsModal("", false)
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected reusable picker overlay, got %q", a.ui.overlay)
	}
	items := a.filteredPickerItems()
	hasToggleAll := false
	for _, it := range items {
		if it.ID == contextualToggleScopeID {
			hasToggleAll = true
		}
		if it.ID == "ui.feed_layout" {
			t.Fatal("tasks contextual modal should not show ui.feed_layout before toggling show-all")
		}
	}
	if !hasToggleAll {
		t.Fatal("contextual modal must expose Show all settings toggle item")
	}

	// Filter to a bool setting (ui.tasks_lane_strip, initially true) and press Enter -> toggles inline to false!
	for _, r := range "ui.tasks_lane_strip" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_lane_strip"})
	if err != nil {
		t.Fatalf("get toggled setting: %v", err)
	}
	if rec.BoolProp("value") {
		t.Fatal("expected selecting bool setting in contextual modal to toggle value from true -> false")
	}
	// Modal stays open in NORMAL mode (must NOT jump back into insert/filter mode) with updated OFF badge.
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected contextual modal to stay open after inline bool toggle, got overlay=%q", a.ui.overlay)
	}
	if a.ui.isOverlayInsert() {
		t.Fatal("expected contextual modal to stay in NORMAL mode after toggling bool setting")
	}
	if got := a.filteredPickerItems(); len(got) == 0 || got[0].ID != "ui.tasks_lane_strip" || got[0].Badge != "OFF" {
		t.Fatalf("expected refreshed OFF badge on ui.tasks_lane_strip in place, got %+v", got)
	}

	// Select an enum setting (ui.tasks_hub_style) -> opens choice picker matching Config!
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	for _, r := range "ui.tasks_hub_style" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected enum setting to open choice picker overlay, got overlay=%q", a.ui.overlay)
	}
	enumItems := a.filteredPickerItems()
	var enumIDs []string
	for _, it := range enumItems {
		enumIDs = append(enumIDs, it.ID)
	}
	if !slices.Contains(enumIDs, "modern") || !slices.Contains(enumIDs, "classic") {
		t.Fatalf("expected enum choices modern/classic, got %v", enumIDs)
	}
	// Small enum picker (< 11 items) must start in NORMAL mode, not filter/insert mode.
	if a.ui.isOverlayInsert() {
		t.Fatalf("expected small enum picker (%d items) to start in NORMAL mode", len(enumItems))
	}
	// Escaping the choice picker must return to contextual settings in NORMAL mode.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayPicker || a.ui.isOverlayInsert() {
		t.Fatalf("expected esc from enum choice picker to return to contextual settings in NORMAL mode, overlay=%q insert=%v", a.ui.overlay, a.ui.isOverlayInsert())
	}
	// Re-open enum choice picker, pick "classic", and confirm it returns to contextual settings in NORMAL mode with updated badge.
	pickFocused(a)
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	for _, r := range "classic" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	styleRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_hub_style"})
	if err != nil {
		t.Fatalf("get updated enum setting: %v", err)
	}
	if styleRec.StringProp("value") != "classic" {
		t.Fatalf("ui.tasks_hub_style = %q, want classic", styleRec.StringProp("value"))
	}
	if a.ui.overlay != overlayPicker || a.ui.isOverlayInsert() {
		t.Fatalf("expected contextual modal to stay open in NORMAL mode after enum pick, overlay=%q insert=%v", a.ui.overlay, a.ui.isOverlayInsert())
	}

	// Select a non-bool/non-enum setting (ui.tasks_hub_page_size, int) -> opens universal record form with zero hidden fields!
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	for _, r := range "ui.tasks_hub_page_size" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected typed int setting to open universal form modal, got overlay=%q", a.ui.overlay)
	}
	fp, ok := a.over.activeFormPage()
	if !ok || fp.Record().ID != "ui.tasks_hub_page_size" {
		t.Fatalf("expected form for ui.tasks_hub_page_size, got ok=%v rec=%+v", ok, fp)
	}
	fieldNames := make([]string, len(fp.Fields()))
	for i, f := range fp.Fields() {
		fieldNames[i] = f.Name
	}
	for _, want := range []string{"title", "value", "category", "description", "id", "kind"} {
		if !slices.Contains(fieldNames, want) {
			t.Fatalf("universal settings form must expose all fields (zero hidden fields); missing %q in %v", want, fieldNames)
		}
	}
	// Closing the record form must return to contextual settings in NORMAL mode.
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayPicker || a.ui.isOverlayInsert() {
		t.Fatalf("expected esc from setting form to return to contextual settings in NORMAL mode, overlay=%q insert=%v", a.ui.overlay, a.ui.isOverlayInsert())
	}

	// Verify opt-out setting `ui.contextual_settings = false` defaults modal to showing all settings.
	_, err = st.Upsert(ctx, "setting", "ui.contextual_settings", map[string]any{
		"title":     "Contextual Settings Modal Scoping",
		"value":     false,
		"valueType": "bool",
	})
	if err != nil {
		t.Fatalf("create opt-out setting: %v", err)
	}
	a.refreshCacheIfNeeded()
	a.openContextualSettingsModal("", false)
	allItems := a.filteredPickerItems()
	foundFeed := false
	for _, it := range allItems {
		if it.ID == "ui.feed_layout" {
			foundFeed = true
			break
		}
	}
	if !foundFeed {
		t.Fatal("opt-out ui.contextual_settings=false must default contextual modal to all settings")
	}
}

func TestContextualSettingsSurfacesRenderedNounSchemasAndOpensSchemaForm(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	a := newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	a.refreshCacheIfNeeded()

	schemas := a.ui.cachedSchemas()
	cases := []struct {
		page        string
		focusedKind string
		want        []string
	}{
		{"tasks", "task", []string{"task", "lane", "pane", "turn"}},
		{"agents", "pane", []string{"pane", "task"}},
		{"questions", "question", []string{"decision", "question"}},
		{"pipelines", "lane", []string{"pipeline", "run", "step", "lane"}},
		{"feed", "turn", []string{"turn", "pane", "summary_report"}},
		{"tasks", "project", []string{"task", "lane", "pane", "turn", "project"}},
	}
	for _, tc := range cases {
		got := renderedNounSchemasForPage(schemas, tc.page, tc.focusedKind)
		gotKinds := make([]string, len(got))
		for i, sc := range got {
			gotKinds[i] = sc.Kind
		}
		for _, wantKind := range tc.want {
			if !slices.Contains(gotKinds, wantKind) {
				t.Errorf("page=%q focused=%q missing rendered noun schema %q in %v", tc.page, tc.focusedKind, wantKind, gotKinds)
			}
		}
	}

	// Open g , on Tasks page: verify rendered noun schemas appear below settings with Rendered Noun Schemas detail.
	a.ui.page = pageTasks
	a.openContextualSettingsModal("", false)
	items := a.filteredPickerItems()
	lastSettingIdx := -1
	firstNounIdx := -1
	foundTaskNoun := false
	for i, it := range items {
		if it.ID == "ui.theme" || it.ID == "ui.tasks_hub_split" {
			if i > lastSettingIdx {
				lastSettingIdx = i
			}
		}
		if it.ID == contextualNounPrefix+"task" {
			foundTaskNoun = true
			if firstNounIdx < 0 {
				firstNounIdx = i
			}
		} else if it.ID == contextualNounPrefix+"lane" || it.ID == contextualNounPrefix+"pane" || it.ID == contextualNounPrefix+"turn" {
			if firstNounIdx < 0 {
				firstNounIdx = i
			}
		}
	}
	if !foundTaskNoun {
		t.Fatal("expected Rendered Noun Schemas section to include task schema on Tasks page")
	}
	if lastSettingIdx >= 0 && firstNounIdx >= 0 && firstNounIdx <= lastSettingIdx {
		t.Fatalf("expected Rendered Noun Schemas section below settings (lastSetting=%d firstNoun=%d)", lastSettingIdx, firstNounIdx)
	}

	// Filter to noun:lane and press Enter -> opens first-class noun:lane record form!
	for _, r := range "noun:lane" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected selecting rendered noun schema to open universal form modal, got overlay=%q", a.ui.overlay)
	}
	fp, ok := a.over.activeFormPage()
	if !ok || fp.Record().Kind != "noun" || fp.Record().ID != "lane" {
		t.Fatalf("expected form for noun:lane, got ok=%v rec=%+v", ok, fp)
	}
	fieldNames := make([]string, len(fp.Fields()))
	for i, f := range fp.Fields() {
		fieldNames[i] = f.Name
	}
	for _, want := range []string{"title", "properties", "columns", "showView", "views"} {
		if !slices.Contains(fieldNames, want) {
			t.Fatalf("noun:lane schema form missing field %q in %v", want, fieldNames)
		}
	}
}

func TestContextualSettingsAgentsIncludesAllNoiseFreeSettings(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	all, err := st.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	if err != nil {
		t.Fatalf("list settings: %v", err)
	}

	expectedDefaults := map[string]bool{
		store.SettingPaneNoiseFreeDefault:   false,
		store.SettingPaneNoiseFreePrompts:   true,
		store.SettingPaneNoiseFreeResponses: true,
		store.SettingPaneNoiseFreeArtifacts: false,
		store.SettingPaneNoiseFreeTools:     false,
		store.SettingPaneNoiseFreeThinking:  false,
	}

	byID := make(map[string]domain.Record, len(all))
	for _, rec := range all {
		byID[rec.ID] = rec
	}
	for id, wantVal := range expectedDefaults {
		rec, ok := byID[id]
		if !ok {
			t.Fatalf("missing seeded Noise-Free setting %q", id)
		}
		if got := rec.BoolProp("value"); got != wantVal {
			t.Fatalf("setting %q default = %v, want %v", id, got, wantVal)
		}
	}

	// Agents contextual settings must list all 6 ui.pane_noise_free_* settings ahead of global ui.theme.
	scoped, _ := contextualSettingsForPage(all, "agents", "pane", false)
	ids := make([]string, len(scoped))
	for i, cs := range scoped {
		ids[i] = cs.Record.ID
	}
	themeIdx := slices.Index(ids, "ui.theme")
	for id := range expectedDefaults {
		idx := slices.Index(ids, id)
		if idx < 0 {
			t.Fatalf("agents contextual settings missing %q; got %v", id, ids)
		}
		if themeIdx >= 0 && idx > themeIdx {
			t.Fatalf("agents contextual setting %q (idx=%d) should rank ahead of global ui.theme (idx=%d)", id, idx, themeIdx)
		}
	}

	// Other pages (e.g. tasks) must not include ui.pane_noise_free_* in their default contextual slice.
	tasksScoped, _ := contextualSettingsForPage(all, "tasks", "task", false)
	for _, cs := range tasksScoped {
		if _, isNF := expectedDefaults[cs.Record.ID]; isNF {
			t.Fatalf("tasks contextual settings should exclude agents-specific setting %q", cs.Record.ID)
		}
	}

	// Verify inline toggle via contextual settings modal on [3] Agents flips ui.pane_noise_free_tools false -> true.
	a := newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	a.ui.page = pageAgents
	a.refreshCacheIfNeeded()
	a.openContextualSettingsModal("", false)
	for _, r := range store.SettingPaneNoiseFreeTools {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	pickFocused(a)
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: store.SettingPaneNoiseFreeTools})
	if err != nil {
		t.Fatalf("get toggled setting: %v", err)
	}
	if !rec.BoolProp("value") {
		t.Fatal("expected toggling ui.pane_noise_free_tools in Agents contextual settings modal to set value=true")
	}
}

func TestConfigAndContextualSettingsAgreeOnBoolAndEnumControls(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	fixtures := []struct {
		id          string
		props       map[string]any
		wantControl domain.ValueControl
		wantBadge   string
		wantColor   string
		wantChoices []string
	}{
		{
			id:          "test.parity_bool",
			props:       map[string]any{"title": "Parity Bool", "valueType": "bool", "value": true},
			wantControl: domain.ControlToggle,
			wantBadge:   "ON",
			wantColor:   "emerald",
		},
		{
			id:          "test.parity_enum",
			props:       map[string]any{"title": "Parity Enum", "valueType": "enum", "options": []string{"modern", "classic"}, "value": "modern"},
			wantControl: domain.ControlChoice,
			wantBadge:   "modern",
			wantColor:   "cyan",
			wantChoices: []string{"modern", "classic"},
		},
		{
			// Exact N-33 regression case: enum setting carrying a raw bool value must resolve as choice, not bool toggle.
			id:          "test.parity_enum_bool_val",
			props:       map[string]any{"title": "Parity Enum BoolVal", "valueType": "enum", "options": []string{"auto", "true", "false"}, "value": true},
			wantControl: domain.ControlChoice,
			wantBadge:   "true",
			wantColor:   "cyan",
			wantChoices: []string{"auto", "true", "false"},
		},
		{
			id:          "test.parity_options_only",
			props:       map[string]any{"title": "Parity Options Only", "options": []string{"ask", "when away"}, "value": "ask"},
			wantControl: domain.ControlChoice,
			wantBadge:   "ask",
			wantColor:   "cyan",
			wantChoices: []string{"ask", "when away"},
		},
	}

	for _, fx := range fixtures {
		if _, err := st.Upsert(ctx, "setting", fx.id, fx.props); err != nil {
			t.Fatalf("upsert %s: %v", fx.id, err)
		}
	}

	a := newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	a.refreshCacheIfNeeded()

	for _, tc := range fixtures {
		t.Run(tc.id, func(t *testing.T) {
			rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: tc.id})
			if err != nil {
				t.Fatalf("get %s: %v", tc.id, err)
			}

			// 1. Shared domain resolution & display badge.
			spec, view := domain.SettingValueView(rec, nil)
			if got := domain.ResolveControl(spec, view); got != tc.wantControl {
				t.Fatalf("ResolveControl = %q, want %q", got, tc.wantControl)
			}
			badge, color := contextualSettingBadge(rec)
			if badge != tc.wantBadge || color != tc.wantColor {
				t.Fatalf("contextualSettingBadge = (%q, %q), want (%q, %q)", badge, color, tc.wantBadge, tc.wantColor)
			}

			// 2. Config page edit_cell effect matches resolved control.
			snap := newPageSnapshot(a)
			cfg := config.Spec().New()
			cfg.Do(config.Tab(3), snap) // Settings tab
			cfg.Do(page.Reveal{Record: rec}, snap)
			cfg.Do(page.Command{Name: "cell_right"}, snap)
			cfg.Do(page.Command{Name: "cell_right"}, snap) // value column
			effects := cfg.Do(page.Command{Name: "edit_cell"}, snap)
			if len(effects) == 0 {
				t.Fatalf("config edit_cell returned no effects")
			}

			// 3. Contextual settings activation matches Config page control.
			a.activateContextualSetting(rec)
			switch tc.wantControl {
			case domain.ControlToggle:
				if _, ok := effects[0].(page.Patch); !ok {
					t.Fatalf("config expected Patch for bool, got %#v", effects[0])
				}
				updated, _ := st.Get(ctx, rec.Ref())
				if updated.BoolProp("value") {
					t.Fatalf("contextual toggle expected value=false, still true")
				}
			case domain.ControlChoice:
				pick, ok := effects[0].(page.Pick)
				if !ok {
					t.Fatalf("config expected Pick for enum, got %#v", effects[0])
				}
				if a.ui.overlay != overlayPicker {
					t.Fatalf("contextual expected choice picker overlay, got %q", a.ui.overlay)
				}
				ctxItems := a.filteredPickerItems()
				if len(pick.Choices) != len(tc.wantChoices) {
					t.Fatalf("config choices = %d, want %d", len(pick.Choices), len(tc.wantChoices))
				}
				for i, want := range tc.wantChoices {
					if pick.Choices[i].ID != want {
						t.Fatalf("config choice[%d] = %q, want %q", i, pick.Choices[i].ID, want)
					}
					if ctxItems[i].ID != want {
						t.Fatalf("contextual choice[%d] = %q, want %q", i, ctxItems[i].ID, want)
					}
				}
			}
		})
	}
}

func TestSmallPickerSkipsAutoFilterAndRespectsOptOut(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	a := newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	a.refreshCacheIfNeeded()

	makeItems := func(n int) []picker.Item {
		out := make([]picker.Item, n)
		for i := range n {
			out[i] = picker.Item{ID: string(rune('a' + i)), Label: string(rune('A' + i))}
		}
		return out
	}

	// 10 items (< 11) must start in NORMAL mode.
	a.openPicker("Small", "", makeItems(10), nil)
	if a.ui.isOverlayInsert() {
		t.Fatal("expected 10-item picker to start in NORMAL mode")
	}
	a.closePicker()

	// 11 items (>= 11) starts in filter/INSERT mode.
	a.openPicker("Large", "", makeItems(11), nil)
	if !a.ui.isOverlayInsert() {
		t.Fatal("expected 11-item picker to start in filter/INSERT mode")
	}
	a.closePicker()

	// Opt-out ui.picker_auto_filter_min=0 restores auto-filter for small pickers.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.picker_auto_filter_min"}, "value", 0); err != nil {
		t.Fatalf("set opt-out: %v", err)
	}
	a.refreshCacheIfNeeded()
	a.openPicker("OptOut", "", makeItems(3), nil)
	if !a.ui.isOverlayInsert() {
		t.Fatal("expected ui.picker_auto_filter_min=0 to start 3-item picker in filter/INSERT mode")
	}
}

func TestShiftSpaceInsertsSpaceInInsertMode(t *testing.T) {
	h := newUI(t)
	h.a.openPicker("Filter", "", make([]picker.Item, 11), nil)
	if !h.a.ui.isOverlayInsert() {
		t.Fatal("expected picker in insert mode")
	}
	for _, raw := range [][]byte{
		[]byte("DO"),
		[]byte("\x1b[32;2u"),
		[]byte("NOT"),
		[]byte("\x1b[27;2;32~"),
		[]byte("start"),
	} {
		for _, k := range keymap.DecodeKeys(raw) {
			h.a.HandleKeyForTest(k)
		}
	}
	got, _, _ := h.a.typedFilter()
	if got != "DO NOT start" {
		t.Fatalf("typed filter = %q, want %q", got, "DO NOT start")
	}
	// Programmatic shift+space with Rune==0 must also insert a literal space.
	h.a.HandleKeyForTest(keymap.Key{Name: "shift+space"})
	h.a.HandleKeyForTest(keymap.Key{Name: "x", Rune: 'x'})
	got, _, _ = h.a.typedFilter()
	if got != "DO NOT start x" {
		t.Fatalf("typed filter after empty-rune shift+space = %q, want %q", got, "DO NOT start x")
	}

	a, _, _ := newReplyRig(t, 140, 42)
	showAt(t, a, pageFeed, "turn-7")
	press(a, "r")
	for _, k := range []keymap.Key{{Name: "a", Rune: 'a'}, {Name: "shift+space"}, {Name: "b", Rune: 'b'}} {
		a.HandleKeyForTest(k)
	}
	if got := a.reply.Text(); got != "a b" {
		t.Fatalf("reply text = %q, want %q", got, "a b")
	}
}

func TestContextualSettingsGroupedHeadersVariantsAndOptOut(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// Verify ui.contextual_settings_grouped is seeded with default true and declared pages.
	setting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.ContextualSettingsGroupedSetting})
	if err != nil {
		t.Fatalf("missing seeded setting %s: %v", domain.ContextualSettingsGroupedSetting, err)
	}
	if !setting.BoolProp("value") {
		t.Fatalf("%s default must be true, got %v", domain.ContextualSettingsGroupedSetting, setting.Props["value"])
	}

	a := newTestAppWithStore(t, st)
	a.SetSize(160, 160)
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	// Verify sandbox page rendered noun schemas include binding and mode.
	sandboxNouns := renderedNounSchemasForPage(a.ui.cachedSchemas(), "sandbox", "")
	var sandboxKinds []string
	for _, sc := range sandboxNouns {
		sandboxKinds = append(sandboxKinds, sc.Kind)
	}
	for _, want := range []string{"binding", "mode"} {
		if !slices.Contains(sandboxKinds, want) {
			t.Errorf("sandbox rendered noun schemas missing %q in %v", want, sandboxKinds)
		}
	}

	// Open grouped Contextual Settings on Tasks and render a full frame.
	a.openContextualSettingsModal("", false)
	items := a.filteredPickerItems()
	for _, it := range items {
		if it.ID == "ui.tasks_hub_split" {
			if it.Group != "Tasks Settings" || it.GroupRing != "THIS PAGE" {
				t.Errorf("tasks setting group = (%q, %q), want (Tasks Settings, THIS PAGE)", it.Group, it.GroupRing)
			}
			if strings.HasPrefix(it.Detail, "[") {
				t.Errorf("grouped setting detail must not start with bracketed scope prefix: %q", it.Detail)
			}
		}
		if it.ID == "ui.theme" {
			if it.Group != "Global & Appearance" || it.GroupRing != "GLOBAL" {
				t.Errorf("global setting group = (%q, %q), want (Global & Appearance, GLOBAL)", it.Group, it.GroupRing)
			}
		}
		if it.ID == contextualNounPrefix+"task" {
			if it.Group != "Rendered Noun Schemas" || it.GroupRing != "SCHEMAS" {
				t.Errorf("noun schema group = (%q, %q), want (Rendered Noun Schemas, SCHEMAS)", it.Group, it.GroupRing)
			}
			if strings.HasPrefix(it.Detail, "[") {
				t.Errorf("grouped noun detail must not start with bracketed prefix: %q", it.Detail)
			}
		}
	}

	renderFrameText := func() string {
		a.renderFrame(io.Discard, nil)
		var b strings.Builder
		w, h := a.screen.Size()
		for y := range h {
			for x := range w {
				r := a.screen.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				b.WriteRune(r)
			}
			b.WriteByte('\n')
		}
		return b.String()
	}

	roomyScr := renderFrameText()
	for _, want := range []string{"▸ Tasks Settings", "THIS PAGE ·", "▸ Global & Appearance", "GLOBAL ·"} {
		if !strings.Contains(roomyScr, want) {
			t.Errorf("grouped contextual settings frame missing %q:\n%s", want, roomyScr)
		}
	}

	// Switch ui.section_header_style to rule -> renders hairline '─' on section headers.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "rule"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	ruleScr := renderFrameText()
	if !strings.Contains(ruleScr, "▸ Tasks Settings") || !strings.Contains(ruleScr, "─") {
		t.Errorf("rule style contextual settings missing header hairline:\n%s", ruleScr)
	}

	// Switch ui.section_header_style to compact -> still renders clean section headers.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}, "value", "compact"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	compactScr := renderFrameText()
	if !strings.Contains(compactScr, "▸ Tasks Settings") {
		t.Errorf("compact style contextual settings missing header:\n%s", compactScr)
	}

	// Opt-out ui.contextual_settings_grouped=false falls back to flat ungrouped rows.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.ContextualSettingsGroupedSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.closePicker()
	a.openContextualSettingsModal("", false)
	flatScr := renderFrameText()
	if strings.Contains(flatScr, "▸ Tasks Settings") || strings.Contains(flatScr, "▸ Global & Appearance") {
		t.Errorf("opt-out %s=false must render flat ungrouped rows without section headers:\n%s", domain.ContextualSettingsGroupedSetting, flatScr)
	}
	flatItems := a.filteredPickerItems()
	for _, it := range flatItems {
		if it.ID == "ui.tasks_hub_split" && !strings.HasPrefix(it.Detail, "[tasks]") {
			t.Errorf("flat fallback detail for ui.tasks_hub_split = %q, want [tasks] prefix", it.Detail)
		}
	}
}
