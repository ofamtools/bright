package app

import (
	"context"
	"slices"
	"testing"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/store"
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
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_lane_strip"})
	if err != nil {
		t.Fatalf("get toggled setting: %v", err)
	}
	if rec.BoolProp("value") {
		t.Fatal("expected selecting bool setting in contextual modal to toggle value from true -> false")
	}
	// Modal stays open (reopened) with updated OFF badge so rapid toggling works seamlessly.
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected contextual modal to stay open after inline bool toggle, got overlay=%q", a.ui.overlay)
	}

	// Select a non-bool setting (ui.tasks_hub_style, enum) -> opens universal record form with zero hidden fields!
	for _, r := range "ui.tasks_hub_style" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected non-bool setting to open universal form modal, got overlay=%q", a.ui.overlay)
	}
	fp, ok := a.activeFormPage()
	if !ok || fp.Record().ID != "ui.tasks_hub_style" {
		t.Fatalf("expected form for ui.tasks_hub_style, got ok=%v rec=%+v", ok, fp)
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
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if a.ui.overlay != overlayForm {
		t.Fatalf("expected selecting rendered noun schema to open universal form modal, got overlay=%q", a.ui.overlay)
	}
	fp, ok := a.activeFormPage()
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
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: store.SettingPaneNoiseFreeTools})
	if err != nil {
		t.Fatalf("get toggled setting: %v", err)
	}
	if !rec.BoolProp("value") {
		t.Fatal("expected toggling ui.pane_noise_free_tools in Agents contextual settings modal to set value=true")
	}
}
