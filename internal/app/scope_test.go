package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

func TestScopeEnabledSettingAndOptOut(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	// Enabled by default even before ui.scope_enabled is explicitly seeded.
	if !a.lib.scopeEnabled() {
		t.Fatalf("expected scopeEnabled()=true by default")
	}

	sc, err := st.Create(ctx, "scope", "scope-1", map[string]any{
		"title":      "Focus Alpha",
		"projectIds": []string{"proj-a"},
		"tags":       []string{},
		"active":     true,
	})
	if err != nil {
		t.Fatalf("create scope: %v", err)
	}
	a.switchScope(sc.ID)
	if got, ok := a.lib.activeScopeRecord(); !ok || got.ID != sc.ID {
		t.Fatalf("expected active scope %s, got (%+v, %v)", sc.ID, got, ok)
	}

	// Disable via ui.scope_enabled=false: activeScopeRecord/Spec report inactive and scopeMatches passes everything.
	_, err = st.Upsert(ctx, "setting", "ui.scope_enabled", map[string]any{
		"title":     "Enable Workspace Scopes",
		"value":     false,
		"valueType": "bool",
	})
	if err != nil {
		t.Fatalf("upsert ui.scope_enabled: %v", err)
	}
	a.reloadCache()

	if a.lib.scopeEnabled() {
		t.Fatalf("expected scopeEnabled()=false when ui.scope_enabled=false")
	}
	if _, ok := a.lib.activeScopeSpec(); ok {
		t.Fatalf("expected no activeScopeSpec when ui.scope_enabled=false")
	}
	unrelated := domain.Record{ID: "task-unrel", Kind: "task", Props: map[string]any{"title": "Other"}}
	if !a.lib.scopeMatches(unrelated) {
		t.Fatalf("expected scopeMatches to return true for all records when scopes disabled")
	}

	// openScopePicker reports disabled cleanly without opening an overlay.
	a.openScopePicker()
	if a.ui.currentOverlay() != overlayNone {
		t.Fatalf("expected no picker overlay when scopes disabled, got %q", a.ui.currentOverlay())
	}
}

func TestScopeSwitchPreservesWorkspaceState(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	projA, _ := st.Create(ctx, "project", "proj-a", map[string]any{"title": "Alpha"})
	projB, _ := st.Create(ctx, "project", "proj-b", map[string]any{"title": "Beta"})

	scopeA, _ := st.Create(ctx, "scope", "scope-a", map[string]any{
		"title":       "Alpha Stream",
		"icon":        "⚡",
		"color":       "cyan",
		"projectIds":  []string{projA.ID},
		"tags":        []string{},
		"layout":      "columns",
		"filterQuery": "oauth",
		"defaultPage": "feed",
	})
	scopeB, _ := st.Create(ctx, "scope", "scope-b", map[string]any{
		"title":       "Beta Ops",
		"icon":        "◈",
		"color":       "amber",
		"projectIds":  []string{projB.ID},
		"tags":        []string{},
		"layout":      "stack",
		"filterQuery": "perf",
		"defaultPage": "agents",
	})
	a.reloadCache()

	// Switch to Alpha: applies Feed page, columns layout, oauth filter, proj-a filter.
	a.switchScope(scopeA.ID)
	if a.ui.currentPage() != pageFeed {
		t.Errorf("page after switching to Alpha = %q, want %q", a.ui.currentPage(), pageFeed)
	}
	if a.ui.paneLayout() != "columns" {
		t.Errorf("layout after switching to Alpha = %q, want columns", a.ui.paneLayout())
	}
	if a.searchBox().Text != "oauth" {
		t.Errorf("search after switching to Alpha = %q, want oauth", a.searchBox().Text)
	}
	if a.ui.activeProject() != projA.ID {
		t.Errorf("activeProject after switching to Alpha = %q, want %q", a.ui.activeProject(), projA.ID)
	}

	// Mutate live workspace state while inside Alpha (move to Tasks, focus layout, search "token").
	a.switchPage(pageTasks)
	a.ui.setMuxLayout("focus")
	a.clearSearch()
	a.pasteSearch("token")

	// Switch to Beta: Alpha's live state must be saved onto scopeA, and Beta's state applied.
	a.switchScope(scopeB.ID)
	if a.ui.currentPage() != pageAgents {
		t.Errorf("page after switching to Beta = %q, want %q", a.ui.currentPage(), pageAgents)
	}
	if a.ui.paneLayout() != "stack" {
		t.Errorf("layout after switching to Beta = %q, want stack", a.ui.paneLayout())
	}
	if a.searchBox().Text != "perf" {
		t.Errorf("search after switching to Beta = %q, want perf", a.searchBox().Text)
	}
	if a.ui.activeProject() != projB.ID {
		t.Errorf("activeProject after switching to Beta = %q, want %q", a.ui.activeProject(), projB.ID)
	}

	savedA, err := st.Get(ctx, scopeA.Ref())
	if err != nil {
		t.Fatalf("get scopeA: %v", err)
	}
	if savedA.BoolProp("active") {
		t.Errorf("scopeA should be inactive after switching to Beta")
	}
	if savedA.StringProp("defaultPage") != "tasks" || savedA.StringProp("layout") != "focus" || savedA.StringProp("filterQuery") != "token" {
		t.Errorf("scopeA workspace state not preserved: page=%q layout=%q filter=%q",
			savedA.StringProp("defaultPage"), savedA.StringProp("layout"), savedA.StringProp("filterQuery"))
	}

	// Switch back to Alpha: restored to Tasks, focus layout, "token" filter!
	a.switchScope(scopeA.ID)
	if a.ui.currentPage() != pageTasks || a.ui.paneLayout() != "focus" || a.searchBox().Text != "token" {
		t.Errorf("restored Alpha state mismatch: page=%q layout=%q search=%q",
			a.ui.currentPage(), a.ui.paneLayout(), a.searchBox().Text)
	}

	// Clear scope -> unscoped global view.
	a.switchScope("")
	if _, ok := a.lib.activeScopeRecord(); ok {
		t.Errorf("expected no active scope after switchScope(\"\")")
	}
	if a.ui.activeProject() != "" || a.searchBox().Text != "" {
		t.Errorf("expected filters cleared on global view: proj=%q search=%q", a.ui.activeProject(), a.searchBox().Text)
	}
}

func TestScopePickerAndMatches(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)

	projA, _ := st.Create(ctx, "project", "proj-a", map[string]any{"title": "Alpha"})
	taskIn, _ := st.Create(ctx, "task", "task-in", map[string]any{"title": "Scoped Task", "projectId": projA.ID})
	taskOut, _ := st.Create(ctx, "task", "task-out", map[string]any{"title": "Outside Task"})
	linkLinked, _ := st.Create(ctx, "link", "link-1", map[string]any{"title": "Linked Doc"})
	_, _ = st.Relate(ctx, linkLinked.Ref(), "in_project", projA.Ref(), nil)

	sc, _ := st.Create(ctx, "scope", "scope-pick-1", map[string]any{
		"title":      "Alpha Desk",
		"projectIds": []string{projA.ID},
		"taskIds":    []string{taskIn.ID},
		"tags":       []string{},
	})
	a.reloadCache()

	// Open scope picker: first item is (All / No Scope), second is Alpha Desk, last is + Create new scope….
	a.openScopePicker()
	if a.ui.currentOverlay() != overlayPicker {
		t.Fatalf("expected overlayPicker, got %q", a.ui.currentOverlay())
	}
	items := a.filteredPickerItems()
	if len(items) != 3 {
		t.Fatalf("expected 3 picker items, got %d: %+v", len(items), items)
	}
	if items[0].ID != "" || !strings.Contains(items[0].Label, "All / No Scope") {
		t.Errorf("first picker item = %+v, want (All / No Scope)", items[0])
	}
	if items[1].ID != sc.ID || !strings.Contains(items[1].Badge, "2 bound") {
		t.Errorf("second picker item = %+v, want %s with 2 bound badge", items[1], sc.ID)
	}
	if items[2].ID != "__new_scope__" {
		t.Errorf("third picker item = %+v, want __new_scope__", items[2])
	}

	// Select Alpha Desk in picker via down + enter.
	sendKeys(a, "down")
	pickFocused(a)
	spec, ok := a.lib.activeScopeSpec()
	if !ok || spec.ID != sc.ID {
		t.Fatalf("expected active scope %s after picker selection, got (%+v, %v)", sc.ID, spec, ok)
	}

	// Verify scopeMatches uses universal domain.ScopeMatchesRecord across direct props and project relations.
	if !a.lib.scopeMatches(taskIn) {
		t.Errorf("expected taskIn to match active scope")
	}
	if !a.lib.scopeMatches(linkLinked) {
		t.Errorf("expected linkLinked (via in_project relation) to match active scope")
	}
	if a.lib.scopeMatches(taskOut) {
		t.Errorf("expected taskOut to be excluded by active scope")
	}

	// Re-open picker and verify active badge moved to Alpha Desk.
	a.openScopePicker()
	reopened := a.filteredPickerItems()
	var alphaItem picker.Item
	for _, it := range reopened {
		if it.ID == sc.ID {
			alphaItem = it
			break
		}
	}
	if alphaItem.Badge != "active" {
		t.Errorf("expected Alpha Desk badge=\"active\", got %q", alphaItem.Badge)
	}
	// Press enter on first item (All / No Scope) to clear active scope.
	pickFocused(a)
	if _, ok := a.lib.activeScopeSpec(); ok {
		t.Errorf("expected scope cleared after selecting (All / No Scope)")
	}
}

func TestActiveScopeMovesATaskToItsOneProject(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)
	projA, _ := st.Create(ctx, "project", "proj-a", map[string]any{"title": "Alpha"})
	projB, _ := st.Create(ctx, "project", "proj-b", map[string]any{"title": "Beta"})
	sc, _ := st.Create(ctx, "scope", "scope-b", map[string]any{"title": "Beta Desk", "projectIds": []string{projB.ID}, "tags": []string{"wave"}})
	a.reloadCache()
	a.switchScope(sc.ID)

	tk, _ := st.Create(ctx, "task", "task-pasted", map[string]any{"title": "Pasted", "projectId": projA.ID})
	_, _ = st.Relate(ctx, tk.Ref(), "in_project", projA.Ref(), nil)
	a.applyActiveScopeToTaskRecord(ctx, tk, false)

	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("projectId") != projB.ID || !slices.Contains(got.Tags(), "wave") {
		t.Errorf("projectId = %q, tags = %v, want %s and wave", got.StringProp("projectId"), got.Tags(), projB.ID)
	}
	if rels, _ := st.Related(ctx, tk.Ref(), "in_project"); len(rels) != 1 || rels[0].To != projB.Ref() {
		t.Errorf("in_project = %+v, want only %s", rels, projB.Ref())
	}
}

// The scope, the project filter and the active project all pre-set the project of a new task.
// None of them brings it back once the owner cleared it in the form.
func TestCreateFormKeepsAClearedProjectCleared(t *testing.T) {
	ctx := context.Background()
	a, st := newProjectsAppHarness(t)
	proj, _ := st.Create(ctx, "project", "proj-a", map[string]any{"title": "Alpha"})
	sc, _ := st.Create(ctx, "scope", "scope-a", map[string]any{"title": "Alpha Desk", "projectIds": []string{proj.ID}, "tags": []string{}})
	if _, err := st.Upsert(ctx, "setting", "project.active", map[string]any{"value": proj.ID}); err != nil {
		t.Fatal(err)
	}
	a.reloadCache()
	a.switchScope(sc.ID)

	create := func(title string, clearProject bool, onCreated func(domain.Record)) domain.Record {
		t.Helper()
		a.createFormWith("task", "", nil, onCreated)
		fp, ok := formPage(a)
		if !ok {
			t.Fatal("no create form")
		}
		for i, f := range fp.Fields() {
			switch {
			case f.Name == "title":
				a.tellOpenModal(form.SetField(i, title))
			case f.Name == "projectId":
				if domain.FormatValue(f.Value) != proj.ID || !f.Preset {
					t.Fatalf("projectId field = %v (preset %v), want %s pre-set", f.Value, f.Preset, proj.ID)
				}
				if clearProject {
					a.tellOpenModal(form.SetField(i, ""))
				}
			}
		}
		sendKeys(a, "ctrl+s")
		all, _ := st.List(ctx, domain.Query{Kind: "task"})
		i := slices.IndexFunc(all, func(r domain.Record) bool { return r.StringProp("title") == title })
		if i < 0 {
			t.Fatalf("task %q was not created", title)
		}
		return all[i]
	}
	if got := create("Kept", false, nil).StringProp("projectId"); got != proj.ID {
		t.Errorf("kept project = %q, want %s", got, proj.ID)
	}
	for title, onCreated := range map[string]func(domain.Record){"Cleared": nil, "Cleared for a picker": func(domain.Record) {}} {
		rec := create(title, true, onCreated)
		if rels, _ := st.Related(ctx, rec.Ref(), "in_project"); rec.StringProp("projectId") != "" || len(rels) != 0 {
			t.Errorf("%s: projectId = %q, in_project = %+v, want none", title, rec.StringProp("projectId"), rels)
		}
	}
}
