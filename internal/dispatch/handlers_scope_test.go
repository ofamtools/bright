package dispatch

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func newScopeTestDispatcher(t *testing.T) (*Dispatcher, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return New(st, catalog.NewDefault(), nil, nil), st
}

func TestScopeCreateListUseClearAndActive(t *testing.T) {
	ctx := context.Background()
	d, st := newScopeTestDispatcher(t)

	projA, _ := st.Create(ctx, "project", "proj-a", map[string]any{"title": "Alpha"})
	task1, _ := st.Create(ctx, "task", "task-1", map[string]any{"title": "Build scopes"})
	pane1, _ := st.Create(ctx, "pane", "pane-1", map[string]any{"title": "Worker 1"})

	// Create scope Alpha and activate immediately.
	resA, handled, err := d.dispatchScopeAction(ctx, "scope.create", map[string]any{
		"title":       "Alpha Focus",
		"description": "Primary workstream",
		"icon":        "⚡",
		"color":       "cyan",
		"projects":    []string{projA.ID},
		"tasks":       task1.ID,
		"panes":       []string{pane1.ID},
		"tags":        "core, #sprint",
		"layout":      "columns",
		"filterQuery": "scope",
		"defaultPage": "feed",
		"pinned":      true,
		"activate":    true,
	})
	if !handled || err != nil {
		t.Fatalf("scope.create Alpha: handled=%v err=%v", handled, err)
	}
	alpha := resA.Done.(domain.Record)
	if !alpha.BoolProp("active") {
		t.Fatalf("expected Alpha to be active after activate=true")
	}

	// Truthful `includes` edges must exist for project, task, and pane.
	rels, err := st.Related(ctx, alpha.Ref(), EdgeScopeIncludes)
	if err != nil {
		t.Fatalf("related: %v", err)
	}
	if len(rels) != 3 {
		t.Fatalf("expected 3 includes edges on Alpha, got %d: %+v", len(rels), rels)
	}

	// Create second scope Beta (inactive).
	resB, handled, err := d.dispatchScopeAction(ctx, "scope.create", map[string]any{
		"title":       "Beta Ops",
		"layout":      "stack",
		"defaultPage": "agents",
	})
	if !handled || err != nil {
		t.Fatalf("scope.create Beta: handled=%v err=%v", handled, err)
	}
	beta := resB.Done.(domain.Record)
	if beta.BoolProp("active") {
		t.Fatalf("expected Beta to start inactive")
	}

	// scope.list highlights active scope and places it first.
	listRes, handled, err := d.dispatchScopeAction(ctx, "scope.list", nil)
	if !handled || err != nil {
		t.Fatalf("scope.list: handled=%v err=%v", handled, err)
	}
	scopes := listRes.Data.([]domain.Record)
	if len(scopes) != 2 || scopes[0].ID != alpha.ID {
		t.Fatalf("scope.list order = %+v, want Alpha first", scopes)
	}
	if !strings.Contains(listRes.Message, "Alpha Focus") {
		t.Errorf("scope.list message %q should highlight active scope", listRes.Message)
	}

	// scope.active reports Alpha + exact bound counts.
	actRes, handled, err := d.dispatchScopeAction(ctx, "scope.active", nil)
	if !handled || err != nil {
		t.Fatalf("scope.active: handled=%v err=%v", handled, err)
	}
	actData := actRes.Data.(map[string]any)
	if active, _ := actData["active"].(bool); !active {
		t.Fatalf("expected active=true, got %+v", actData)
	}
	counts := actData["counts"].(map[string]int)
	if counts["projects"] != 1 || counts["tasks"] != 1 || counts["panes"] != 1 || counts["tags"] != 2 || counts["total"] != 5 {
		t.Errorf("unexpected counts: %+v", counts)
	}

	// Switch to Beta by title, preserving previous scope's live snapshot props.
	useRes, handled, err := d.dispatchScopeAction(ctx, "scope.use", map[string]any{
		"id":              "Beta Ops",
		"prevPage":        "tasks",
		"prevLayout":      "focus",
		"prevFilterQuery": "updated-query",
	})
	if !handled || err != nil {
		t.Fatalf("scope.use Beta: handled=%v err=%v", handled, err)
	}
	usedBeta := useRes.Done.(domain.Record)
	if usedBeta.ID != beta.ID || !usedBeta.BoolProp("active") {
		t.Fatalf("expected Beta active, got %+v", usedBeta)
	}

	// Verify setting:scope.active == beta.ID and Alpha is deactivated with preserved snapshot props!
	settingRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "scope.active"})
	if err != nil || settingRec.StringProp("value") != beta.ID {
		t.Fatalf("setting:scope.active = %q (err=%v), want %q", settingRec.StringProp("value"), err, beta.ID)
	}
	alphaAfter, _ := st.Get(ctx, alpha.Ref())
	if alphaAfter.BoolProp("active") {
		t.Errorf("Alpha should be inactive after switching to Beta")
	}
	if alphaAfter.StringProp("defaultPage") != "tasks" || alphaAfter.StringProp("layout") != "focus" || alphaAfter.StringProp("filterQuery") != "updated-query" {
		t.Errorf("Alpha snapshot props not preserved: page=%q layout=%q filter=%q",
			alphaAfter.StringProp("defaultPage"), alphaAfter.StringProp("layout"), alphaAfter.StringProp("filterQuery"))
	}

	// Clear active scope.
	clearRes, handled, err := d.dispatchScopeAction(ctx, "scope.clear", map[string]any{
		"prevPage":   "pipelines",
		"prevLayout": "grid",
	})
	if !handled || err != nil {
		t.Fatalf("scope.clear: handled=%v err=%v", handled, err)
	}
	if clearRes.Meta["activeId"] != "" {
		t.Errorf("expected empty activeId after clear, got %+v", clearRes.Meta)
	}
	settingAfterClear, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "scope.active"})
	if settingAfterClear.StringProp("value") != "" {
		t.Errorf("setting:scope.active should be empty after clear, got %q", settingAfterClear.StringProp("value"))
	}
	betaAfterClear, _ := st.Get(ctx, beta.Ref())
	if betaAfterClear.BoolProp("active") {
		t.Errorf("Beta should be inactive after scope.clear")
	}
	if betaAfterClear.StringProp("defaultPage") != "pipelines" || betaAfterClear.StringProp("layout") != "grid" {
		t.Errorf("Beta snapshot props not preserved on clear: page=%q layout=%q",
			betaAfterClear.StringProp("defaultPage"), betaAfterClear.StringProp("layout"))
	}

	// scope.active reports inactive.
	actCleared, _, err := d.dispatchScopeAction(ctx, "scope.active", nil)
	if err != nil {
		t.Fatalf("scope.active after clear: %v", err)
	}
	if actCleared.Data.(map[string]any)["active"].(bool) {
		t.Errorf("expected active=false after clear")
	}
}

func TestScopeBindUnbindAndRelations(t *testing.T) {
	ctx := context.Background()
	d, st := newScopeTestDispatcher(t)

	proj, _ := st.Create(ctx, "project", "proj-x", map[string]any{"title": "Proj X"})
	task, _ := st.Create(ctx, "task", "task-x", map[string]any{"title": "Task X"})
	pane, _ := st.Create(ctx, "pane", "pane-x", map[string]any{"title": "Pane X"})
	sidePane, _ := st.Create(ctx, "pane", "pane-side-x", map[string]any{"title": "Side Shell"})

	res, _, err := d.dispatchScopeAction(ctx, "scope.create", map[string]any{
		"title":    "Binding Scope",
		"activate": true,
	})
	if err != nil {
		t.Fatalf("scope.create: %v", err)
	}
	sc := res.Done.(domain.Record)

	// Bind project, task, pane, sidePane, and tag to the active scope (omitting scopeId).
	for _, bindArgs := range []map[string]any{
		{"ref": "project:" + proj.ID},
		{"refKind": "task", "refId": task.ID},
		{"paneId": pane.ID},
		{"sidePaneId": sidePane.ID},
		{"tag": "#backend"},
	} {
		if _, handled, err := d.dispatchScopeAction(ctx, "scope.bind", bindArgs); !handled || err != nil {
			t.Fatalf("scope.bind %+v: handled=%v err=%v", bindArgs, handled, err)
		}
	}

	fresh, _ := st.Get(ctx, sc.Ref())
	spec := domain.ParseScope(fresh)
	if !slices.Equal(spec.ProjectIDs, []string{proj.ID}) ||
		!slices.Equal(spec.TaskIDs, []string{task.ID}) ||
		!slices.Equal(spec.PaneIDs, []string{pane.ID}) ||
		!slices.Equal(spec.SidePaneIDs, []string{sidePane.ID}) ||
		!slices.Equal(spec.Tags, []string{"backend"}) {
		t.Fatalf("unexpected bound spec: %+v", spec)
	}

	rels, err := st.Related(ctx, sc.Ref(), EdgeScopeIncludes)
	if err != nil || len(rels) != 4 {
		t.Fatalf("expected 4 includes relations, got %d (err=%v)", len(rels), err)
	}

	// Unbind sidePane & project using explicit scopeId.
	if _, _, err := d.dispatchScopeAction(ctx, "scope.unbind", map[string]any{
		"scopeId": sc.ID,
		"ref":     "sidePane:" + sidePane.ID,
	}); err != nil {
		t.Fatalf("scope.unbind sidePane: %v", err)
	}
	if _, _, err := d.dispatchScopeAction(ctx, "scope.unbind", map[string]any{
		"scopeId":   sc.ID,
		"projectId": proj.ID,
	}); err != nil {
		t.Fatalf("scope.unbind project: %v", err)
	}

	fresh, _ = st.Get(ctx, sc.Ref())
	spec = domain.ParseScope(fresh)
	if len(spec.ProjectIDs) != 0 || len(spec.SidePaneIDs) != 0 {
		t.Fatalf("expected project & sidePane unbound, got %+v", spec)
	}
	if !slices.Equal(spec.TaskIDs, []string{task.ID}) || !slices.Equal(spec.PaneIDs, []string{pane.ID}) {
		t.Fatalf("remaining bindings altered unexpectedly: %+v", spec)
	}

	rels, _ = st.Related(ctx, sc.Ref(), EdgeScopeIncludes)
	if len(rels) != 2 {
		t.Fatalf("expected 2 remaining includes relations after unbind, got %d: %+v", len(rels), rels)
	}
}

func TestScopePickAndNonScopeRouting(t *testing.T) {
	ctx := context.Background()
	d, _ := newScopeTestDispatcher(t)

	// Non-scope action returns handled=false.
	if _, handled, err := d.dispatchScopeAction(ctx, "task.list", nil); handled || err != nil {
		t.Fatalf("non-scope action should return handled=false, got handled=%v err=%v", handled, err)
	}

	// Headless scope.pick returns UIEffect.
	pickRes, handled, err := d.dispatchScopeAction(ctx, "scope.pick", nil)
	if !handled || err != nil || pickRes.UIEffect != "scope.pick" {
		t.Fatalf("headless scope.pick = (%+v, %v, %v)", pickRes, handled, err)
	}

	// With uiHook attached, scope.pick delegates to the TUI hook.
	hookCalled := false
	d.SetUIHandler(func(actionID string, args map[string]any) (Result, bool, error) {
		if actionID == "scope.pick" {
			hookCalled = true
			return Result{Message: "Opened scope picker"}, true, nil
		}
		return Result{}, false, nil
	})
	hookRes, handled, err := d.dispatchScopeAction(ctx, "scope.pick", nil)
	if !handled || err != nil || !hookCalled || hookRes.Message != "Opened scope picker" {
		t.Fatalf("hooked scope.pick failed: called=%v res=%+v err=%v", hookCalled, hookRes, err)
	}
}
