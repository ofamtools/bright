package app

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

func TestModalFilterModeCyclesBindingsSearchBoxAndCustomStoreRecords(t *testing.T) {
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

	// Open Config -> Bindings tab and activate `/` inline filter editing.
	a.openHostedPage(pageConfig, config.Tab(1))
	a.refreshCacheIfNeeded()
	a.ui.searchEditing = true

	if _, on := a.filterKind(); !on {
		t.Fatal("inline page search editing must be recognized as filterable for filter mode cycling")
	}

	wantCycle := []filterMode{"substring", "regex", "exact", "facet", "binding.key", "binding.action", "fuzzy"}
	for _, want := range wantCycle {
		got := a.cycleModalFilterMode()
		if got != want {
			t.Fatalf("Config Bindings filter cycle got %q, want %q", got, want)
		}
		if f, ok := a.hostedFacts(); !ok || f.Extra["filterMode"] != string(want) {
			t.Fatalf("Config page facts filterMode = %q, want %q", f.Extra["filterMode"], want)
		}
	}

	// Verify exact mode filtering works on pickers and actions.
	items := []picker.Item{
		{ID: "ui.quit", Label: "Quit"},
		{ID: "ui.quit_all", Label: "Quit All"},
	}
	exactHits := picker.FilterItems(items, domain.ResolveFilterMode(nil, "exact"), "quit")
	if len(exactHits) != 1 || exactHits[0].ID != "ui.quit" {
		t.Fatalf("exact picker filter expected [ui.quit], got %+v", exactHits)
	}

	specs := []catalog.ActionSpec{
		{ID: "ui.quit", Title: "Quit", DefaultKey: "q"},
		{ID: "ui.quit_now", Title: "Quit Now", DefaultKey: "Q"},
	}
	actHits := filterActionsWithMode(specs, domain.ResolveFilterMode(nil, "exact"), "ui.quit")
	if len(actHits) != 1 || actHits[0].ID != "ui.quit" {
		t.Fatalf("exact action filter expected [ui.quit], got %+v", actHits)
	}

	// Store custom data-driven filter_mode record and confirm applicableFilterModes reads it live.
	_, err = st.Create(ctx, "filter_mode", "custom.exact", map[string]any{
		"name":       "Exact",
		"targetKind": "*",
		"matchType":  "exact",
		"badge":      "EXACT",
		"color":      "emerald",
		"order":      5,
		"enabled":    true,
	})
	if err != nil {
		t.Fatalf("create custom filter_mode: %v", err)
	}
	a.reads.forget()
	modes := a.lib.applicableFilterModes("binding")
	ids := make([]string, len(modes))
	for i, m := range modes {
		ids[i] = m.ID
	}
	if !slices.Contains(ids, "custom.exact") {
		t.Fatalf("expected stored filter_mode record 'custom.exact' in applicableFilterModes, got %v", ids)
	}

	// Verify Config -> Bindings `/pane` renders minor.pane + pane.zoom in screen cells with non-Focus match highlights.
	a.ui.searchEditing = false
	a.openHostedPage(pageConfig, config.Tab(1))
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	for _, r := range "pane.zoom" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	txt := screenText(a)
	if !strings.Contains(txt, "minor.pane") || !strings.Contains(txt, "pane.zoom") {
		t.Fatalf("expected Config -> Bindings /pane.zoom screen to show minor.pane + pane.zoom:\n%s", txt)
	}
	pal := a.ui.cache.palette
	hlCount := 0
	w, h := a.screen.Size()
	for y := 3; y < h-1; y++ {
		for x := 0; x < w; x++ {
			cell := a.screen.CellAt(x, y)
			if cell.FG == pal.Amber && (cell.Attrs&vt.AttrUnderline) != 0 {
				hlCount++
			}
		}
	}
	if hlCount == 0 {
		t.Fatal("expected Config -> Bindings /pane to render underlined non-Focus match highlights")
	}
}

func newTestAppWithStore(t *testing.T, st *store.Store) *App {
	t.Helper()
	cat := catalog.NewDefault()
	disp := dispatch.New(st, cat, nil, nil)
	return New(Options{
		Store:      st,
		Catalog:    cat,
		Dispatcher: disp,
	})
}

func TestDynamicFilterModeKeyRebindUpdatesRenderedUI(t *testing.T) {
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
	a.SetSize(220, 40) // wide enough for the pill beside the tabs of Config
	render := func() string {
		var sink bytes.Buffer
		a.RenderFrame(&sink)
		return screenText(a)
	}

	// Default names ^m in the search line and in the mode pills.
	a.openHostedPage(pageConfig, config.Tab(1))
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "/", Rune: '/'})
	for _, r := range "pane" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	if txt := render(); !strings.Contains(txt, "^m mode") || strings.Count(txt, "FUZZY · ^m") != 2 {
		t.Fatalf("default filter UI must show ^m in the search line and both pills:\n%s", txt)
	}

	// Rebind ui.filter_mode.cycle in store -> rendered search line, pill, and palette footer update live.
	for _, id := range []string{"bind.modal.filter_mode.insert", "bind.filter.mode.normal", "bind.modal.filter_mode.picker"} {
		if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: id}, "key", "ctrl+k"); err != nil {
			t.Fatalf("rebind %s: %v", id, err)
		}
	}
	a.reloadCache()
	if txt := render(); !strings.Contains(txt, "^k mode") || strings.Count(txt, "FUZZY · ^k") != 2 || strings.Contains(txt, "^m") {
		t.Fatalf("rebound ctrl+k must update search line and pill live:\n%s", txt)
	}

	// Open Command Palette (insert mode) and verify live rebound key appears in footer.
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.HandleKeyForTest(keymap.Key{Name: ":", Rune: ':'})
	if txt := render(); !strings.Contains(txt, "ctrl+k mode") || !strings.Contains(txt, "FUZZY · ^k") || strings.Contains(txt, "ctrl+r mode") {
		t.Fatalf("palette footer must reflect rebound ctrl+k:\n%s", txt)
	}

	// Rebind to alt+f and verify non-ctrl key renders verbatim in both footer and pill.
	for _, id := range []string{"bind.modal.filter_mode.insert", "bind.filter.mode.normal"} {
		if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: id}, "key", "alt+f"); err != nil {
			t.Fatalf("rebind %s to alt+f: %v", id, err)
		}
	}
	a.reloadCache()
	if txt := render(); !strings.Contains(txt, "alt+f mode") || !strings.Contains(txt, "FUZZY · alt+f") {
		t.Fatalf("palette footer must reflect rebound alt+f:\n%s", txt)
	}

	// Disable the insert binding -> footer omits the dead mode hint cleanly (no stale default).
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "binding", ID: "bind.modal.filter_mode.insert"}, "enabled", false); err != nil {
		t.Fatalf("disable insert binding: %v", err)
	}
	a.reloadCache()
	if txt := render(); strings.Contains(txt, "alt+f mode") || strings.Count(txt, "FUZZY · alt+f") != 1 || strings.Contains(txt, "ctrl+m mode") || strings.Contains(txt, "ctrl+r mode") {
		t.Fatalf("disabled binding must be omitted cleanly from palette footer:\n%s", txt)
	}
}

func TestFilterActionEntriesInPlaceRanksWithinScope(t *testing.T) {
	entries := []overlayActionItem{
		// ScopeNoun: description-only match listed BEFORE title match.
		{scope: keymap.ScopeNoun, spec: catalog.ActionSpec{ID: "task.notes", Title: "Toggle notes", Description: "Show agent notes"}},
		{scope: keymap.ScopeNoun, spec: catalog.ActionSpec{ID: "task.dispatch_agent", Title: "Dispatch agent", Description: "Send to worker"}},
		// ScopeGlobal: description-only matches listed BEFORE Title and ID matches.
		{scope: keymap.ScopeGlobal, spec: catalog.ActionSpec{ID: "app.about", Title: "About mabuchii", Description: "Shows installed agent CLIs"}},
		{scope: keymap.ScopeGlobal, spec: catalog.ActionSpec{ID: "page.hide", Title: "Hide a page", Description: "Hides a new page of an agent"}},
		{scope: keymap.ScopeGlobal, spec: catalog.ActionSpec{ID: "agent.event", Title: "Report lifecycle event", Description: "Record event"}},
		{scope: keymap.ScopeGlobal, spec: catalog.ActionSpec{ID: "pane.pick", Title: "Pick live agent pane", Description: "Choose a pane"}},
	}

	got := filterActionEntriesInPlace(entries, domain.ResolveFilterMode(nil, "substring"), "agent")
	if len(got) != 6 {
		t.Fatalf("got %d matches, want 6", len(got))
	}
	// Scope grouping preserved: both ScopeNoun entries stay ahead of ScopeGlobal.
	if got[0].scope != keymap.ScopeNoun || got[1].scope != keymap.ScopeNoun {
		t.Fatalf("scope grouping broken: got scopes %v, %v", got[0].scope, got[1].scope)
	}
	// Within ScopeNoun: Title/ID match ranks above description-only match.
	if got[0].spec.ID != "task.dispatch_agent" {
		t.Fatalf("ScopeNoun top match = %q, want task.dispatch_agent", got[0].spec.ID)
	}
	// Within ScopeGlobal: ID-prefix (agent.event) & Title-word (pane.pick) rank ABOVE description-only (app.about & page.hide).
	if got[2].spec.ID != "agent.event" || got[3].spec.ID != "pane.pick" {
		t.Fatalf("ScopeGlobal top matches = [%q, %q], want [agent.event, pane.pick]", got[2].spec.ID, got[3].spec.ID)
	}
	if got[4].spec.ID != "app.about" || got[5].spec.ID != "page.hide" {
		t.Fatalf("ScopeGlobal description-only tail = [%q, %q], want [app.about, page.hide]", got[4].spec.ID, got[5].spec.ID)
	}
}

func TestInspectorTopActionsStayPopulatedWhileModalOpen(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	if _, err := st.Create(ctx, "task", "task-1", map[string]any{"title": "Ship release"}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	a := newTestAppWithStore(t, st)
	a.SetSize(200, 42)
	a.ui.inspectorOpen = true
	a.switchPage(pageTasks)
	a.reloadCache()

	// Open Contextual Actions modal (`;`) — Inspector TOP ACTIONS must still list normal-mode actions!
	a.HandleKeyForTest(keymap.Key{Name: ";", Rune: ';'})
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	txt := screenText(a)
	if !strings.Contains(txt, "TOP ACTIONS") {
		t.Fatalf("expected TOP ACTIONS section in Inspector:\n%s", txt)
	}
	// Also verify footer lists all 5 modes.
	if !strings.Contains(txt, "fuzzy/substr/regex/exact/facet") {
		t.Fatalf("expected modal footer to list all 5 filter modes:\n%s", txt)
	}
	// Verify inspectorTopActions with normalized facts returns non-empty bindings while overlay is open.
	f := a.currentFacts()
	f.MajorMode = "normal"
	f.OverlayOpen = false
	f.OverlayKind = ""
	if acts := a.inspectorTopActions(f, "task"); len(acts) == 0 {
		t.Fatal("expected non-empty inspectorTopActions for task while overlayActions is open")
	}
}
