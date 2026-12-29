package tasks

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func drawTasksScreen(t *testing.T, p page.Page, s page.Snapshot, w, h int) string {
	t.Helper()
	scr := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	scr.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{
		Screen:  scr,
		Area:    render.Rect{X: 0, Y: 0, W: w, H: h},
		Palette: pal,
		Live:    true,
	}, s)
	return screenPlain(scr)
}

func TestLaneViewsAutoWaveAndCycleModes(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 150, 36, 150
	s.flags["ui.tasks_hub_filter_bar"] = true

	tk := rec("task", "t1", map[string]any{"title": "Ship Tier 3", "status": "in_progress", "priority": "p1"})
	s.records["task"] = []domain.Record{tk}
	s.records["lane"] = []domain.Record{
		rec("lane", "l-w3-a", map[string]any{
			"title": "Dual-parent lanes", "laneStatus": "running", "taskId": "t1",
			"wave": "tier-3", "tags": []string{"lane", "tasks", "agents"},
		}),
		rec("lane", "l-w3-b", map[string]any{
			"title": "Summary tagging", "laneStatus": "done", "taskId": "t1",
			"tags": []string{"lane", "wave:tier-3", "summary"},
		}),
		rec("lane", "l-w2-a", map[string]any{
			"title": "Pipelines polish", "laneStatus": "done", "taskId": "t1",
			"wave": "tier-2", "feature": "pipelines",
		}),
	}

	p.Do(FocusHub(1), s) // Lanes tab
	facts := p.Facts(s)
	if facts.Extra["lanes"] != "true" || facts.Extra["hubFocus"] != "true" {
		t.Fatalf("expected hubFocus && lanes facts, got %+v", facts.Extra)
	}

	// Verify page-local keys v and t g are registered for hubFocus && lanes && !dockFocus.
	var hasV, hasT bool
	for _, k := range fullSpec.Keys {
		if k.Name == "v" && strings.Contains(k.When, "lanes") {
			hasV = true
		}
		if k.Name == "t g" && strings.Contains(k.When, "lanes") {
			hasT = true
		}
	}
	if !hasV || !hasT {
		t.Fatalf("missing page-local keys on Lanes tab: v=%v t g=%v", hasV, hasT)
	}

	// 1. Auto mode defaults to Wave when ANY lane is running.
	waveOut := drawTasksScreen(t, p, s, 150, 36)
	for _, want := range []string{"Wave (auto)", "wave:tier-3", "1/2 · 1 running", "wave:tier-2", "1/1 done", "Dual-parent lanes", "Pipelines polish"} {
		if !strings.Contains(waveOut, want) {
			t.Errorf("auto wave view missing %q:\n%s", want, waveOut)
		}
	}

	// 2. Cycle to Feature mode: multi-tag lane l-w3-a appears under BOTH #agents and #tasks.
	p.Do(HubAction("task.hub_cycle_lane_scope", ""), s)
	featOut := drawTasksScreen(t, p, s, 150, 36)
	for _, want := range []string{"Feature", "#agents", "#tasks", "#summary", "#pipelines"} {
		if !strings.Contains(featOut, want) {
			t.Errorf("feature view missing %q:\n%s", want, featOut)
		}
	}
	if count := strings.Count(featOut, "Dual-parent lanes"); count != 2 {
		t.Errorf("multi-tag lane Dual-parent lanes rendered %d times in feature view, want 2:\n%s", count, featOut)
	}
	// Selecting the second occurrence of l-w3-a must NOT jump back to index 0 on settle.
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Settle{W: 150, H: 36}, s)
	if got := p.Facts(s).Cursor.At; got != 1 {
		t.Errorf("cursor jumped from second occurrence of multi-tag lane: At=%d, want 1", got)
	}

	// 3. Cycle to Both mode: displays Wave + Feature headers together.
	p.Do(HubAction("task.hub_cycle_lane_scope", ""), s)
	bothOut := drawTasksScreen(t, p, s, 150, 36)
	for _, want := range []string{"Both", "wave:tier-3", "#tasks", "wave:tier-2", "#pipelines"} {
		if !strings.Contains(bothOut, want) {
			t.Errorf("both view missing %q:\n%s", want, bothOut)
		}
	}

	// 4. Cycle to Tree mode.
	p.Do(HubAction("task.hub_cycle_lane_scope", ""), s)
	treeOut := drawTasksScreen(t, p, s, 150, 36)
	if !strings.Contains(treeOut, "Tree") || !strings.Contains(treeOut, "Dual-parent lanes") {
		t.Errorf("tree view missing expected content:\n%s", treeOut)
	}

	// 5. Tag cycling on Lanes tab narrows rows to matching tag, then returns to All.
	p.Do(HubAction("task.hub_cycle_tag", "pipelines"), s)
	tagOut := drawTasksScreen(t, p, s, 150, 36)
	if !strings.Contains(tagOut, "#pipelines") || !strings.Contains(tagOut, "Pipelines polish") {
		t.Errorf("tag filtered view missing Pipelines polish:\n%s", tagOut)
	}
	if strings.Contains(tagOut, "Summary tagging") {
		t.Errorf("tag filtered view should exclude non-matching lane Summary tagging:\n%s", tagOut)
	}
	p.Do(HubAction("task.hub_cycle_tag", "all"), s)
	allOut := drawTasksScreen(t, p, s, 150, 36)
	if !strings.Contains(allOut, "Summary tagging") {
		t.Errorf("clearing lane tag filter should restore Summary tagging")
	}
}

func TestTasksCustomMultiTagViewsAnyAndAllMatch(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New()
	s := newFakeSnap()
	s.w, s.h, s.fw = 150, 36, 150
	s.flags["ui.custom_tag_views"] = true

	s.records["task"] = []domain.Record{
		rec("task", "t-ui", map[string]any{"title": "UI Polish", "status": "todo", "tags": []string{"ui"}}),
		rec("task", "t-api", map[string]any{"title": "API Auth", "status": "in_progress", "tags": []string{"api"}}),
		rec("task", "t-both", map[string]any{"title": "Full Stack", "status": "todo", "tags": []string{"ui", "api"}}),
		rec("task", "t-docs", map[string]any{"title": "Write Docs", "status": "todo", "tags": []string{"docs"}}),
	}

	// With zero scope records, built-in 4 views are completely unchanged.
	baseViews := allTaskViews(allTasks(s), map[string]hubGroups{}, s, new(activeView).picker(s))
	if len(baseViews) != 4 {
		t.Fatalf("base view count = %d, want 4", len(baseViews))
	}

	// Add two custom tag-based scope views: one ANY-match (default) and one ALL-match.
	s.records["scope"] = []domain.Record{
		rec("scope", "sc-any", map[string]any{
			"title": "#ui + #api", "tags": []string{"ui", "api"}, "color": "pink",
		}),
		rec("scope", "sc-all", map[string]any{
			"title": "UI & API Exact", "tags": []string{"ui", "api"}, "tagMatch": "all", "color": "cyan",
		}),
	}

	// Top bar renders custom tag views alongside All/Active/Needs You/Done.
	out := drawTasksScreen(t, p, s, 150, 36)
	for _, want := range []string{"All (4)", "Active (1)", "Done (0)", "#ui + #api (3)", "UI & API Exact (1)"} {
		if !strings.Contains(out, want) {
			t.Errorf("Tasks view bar missing %q:\n%s", want, out)
		}
	}

	// Switching to ANY-match custom tag view shows t-ui, t-api, t-both (excludes t-docs).
	p.Do(HubAction("task.hub_cycle_view", "sc-any"), s)
	anyOut := drawTasksScreen(t, p, s, 150, 36)
	for _, want := range []string{"UI Polish", "API Auth", "Full Stack"} {
		if !strings.Contains(anyOut, want) {
			t.Errorf("ANY tag view missing %q", want)
		}
	}
	if strings.Contains(anyOut, "Write Docs") {
		t.Errorf("ANY tag view must exclude Write Docs")
	}

	// Switching to ALL-match custom tag view shows only Full Stack.
	p.Do(HubAction("task.hub_cycle_view", "sc-all"), s)
	allOut := drawTasksScreen(t, p, s, 150, 36)
	if !strings.Contains(allOut, "Full Stack") {
		t.Errorf("ALL tag view missing Full Stack")
	}
	for _, forbid := range []string{"UI Polish", "API Auth", "Write Docs"} {
		if strings.Contains(allOut, forbid) {
			t.Errorf("ALL tag view must exclude %q", forbid)
		}
	}

	// Interactive create tag view opens a multi-select picker over workspace tags.
	eff := p.Do(HubAction("task.hub_create_tag_view", ""), s)
	if len(eff) != 1 {
		t.Fatalf("task.hub_create_tag_view effects = %#v, want 1 Pick", eff)
	}
	pk, ok := eff[0].(page.Pick)
	if !ok || !pk.Many || pk.Arg != "task.hub_create_tag_view" {
		t.Fatalf("expected multi-select tag Pick, got %#v", eff[0])
	}
	choiceIDs := make([]string, len(pk.Choices))
	for i, c := range pk.Choices {
		choiceIDs[i] = c.ID
	}
	if !slices.Equal(choiceIDs, []string{"api", "docs", "ui"}) {
		t.Errorf("tag picker choices = %v, want [api docs ui]", choiceIDs)
	}

	// Submitting chosen tags emits page.Run{Action: "scope.create"} with tagMatch="any".
	runEff := p.Do(HubAction("task.hub_create_tag_view", "ui,docs"), s)
	if len(runEff) != 1 {
		t.Fatalf("create tag view run effects = %#v, want 1 Run", runEff)
	}
	run, ok := runEff[0].(page.Run)
	if !ok || run.Action != "scope.create" || run.Args["tagMatch"] != domain.ScopeTagMatchAny {
		t.Fatalf("unexpected Run effect: %#v", runEff[0])
	}

	// Opt-out setting ui.custom_tag_views=false hides custom tag views.
	s.flags["ui.custom_tag_views"] = false
	if views := allTaskViews(allTasks(s), map[string]hubGroups{}, s, new(activeView).picker(s)); len(views) != 4 {
		t.Errorf("custom views should be hidden when ui.custom_tag_views=false, got %d views", len(views))
	}
}
