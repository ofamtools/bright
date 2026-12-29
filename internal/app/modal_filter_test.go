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
		t.Fatal("inline page search editing must be recognized as filterable for ctrl+r mode cycling")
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
	for _, r := range "pane" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	txt := screenText(a)
	if !strings.Contains(txt, "minor.pane") || !strings.Contains(txt, "pane.zoom") {
		t.Fatalf("expected Config -> Bindings /pane screen to show minor.pane + pane.zoom:\n%s", txt)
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
