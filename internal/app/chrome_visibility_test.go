package app

import (
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func chromeRowText(scr *render.Screen, y, w int) string {
	var b strings.Builder
	for x := range w {
		r := scr.CellAt(x, y).Rune
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

func TestChromeVisibilityOptOutSettingsAndPagesMetadata(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Verify explicit `pages` metadata on a custom setting prioritizes it on declared pages
	// and keeps it out of unrelated pages.
	if _, err := st.Create(ctx, "setting", "ui.custom_pages_probe", map[string]any{
		"title": "Custom Pages Probe", "value": true, "valueType": "bool",
		"category": "navigation", "pages": []string{"tasks", "today"},
	}); err != nil {
		t.Fatal(err)
	}
	all, err := st.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pg := range []string{"tasks", "today"} {
		scoped, _ := contextualSettingsForPage(all, pg, "", false)
		if !slices.ContainsFunc(scoped, func(c contextualSetting) bool { return c.Record.ID == "ui.custom_pages_probe" && c.Priority == 0 }) {
			t.Fatalf("expected ui.custom_pages_probe at priority 0 on %s", pg)
		}
	}
	feedScoped, _ := contextualSettingsForPage(all, "feed", "", false)
	if slices.ContainsFunc(feedScoped, func(c contextualSetting) bool { return c.Record.ID == "ui.custom_pages_probe" }) {
		t.Fatalf("ui.custom_pages_probe should not leak onto feed page")
	}

	// Verify chrome visibility opt-outs on top bar, bottom bar, and side tabs.
	a := newTestAppWithStore(t, st)
	a.SetSize(140, 30)
	a.refreshCacheIfNeeded()
	pal := a.ui.currentPalette()
	facts := a.currentFacts()

	// 1. ui.topbar_right_stats = off hides badges and frame timing.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.topbar_right_stats"}, "value", "off"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	for _, sw := range []int{140, 30} { // the badges give their room to the tabs, also in a small window
		if bar := a.planTopBar(sw, "", a.topBadges(pal, facts), pal); badgesWidth(bar.badges...) != 0 {
			t.Fatalf("hidden badges still take room at %d columns: %+v", sw, bar.badges)
		}
	}
	a.screen.BeginFrame(pal.Bg)
	a.chrome.drawBarEnd(a.topBadges(pal, facts), 10, 140, pal, facts)
	if row := strings.TrimSpace(chromeRowText(a.screen, 0, 140)); row != "" {
		t.Fatalf("expected empty top-bar right cluster when ui.topbar_right_stats=off, got %q", row)
	}

	// 2. ui.bottombar_hints = off hides key hints.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.bottombar_hints"}, "value", "off"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.bottombar_sys_stats"}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.screen.BeginFrame(pal.Bg)
	a.drawBottomBar(140, 29, pal, facts)
	if row := strings.TrimSpace(chromeRowText(a.screen, 29, 140)); row != "" {
		t.Fatalf("expected empty bottom bar when hints=off and sys_stats=false, got %q", row)
	}

	// 3. ui.side_tabs_badges = false hides count badge on side-tab rows.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.side_tabs_badges"}, "value", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.screen.BeginFrame(pal.Bg)
	a.drawSideRow(render.Rect{X: 0, Y: 2, W: 22, H: 1}, sideRow{
		target: "tasks",
		page:   domain.PageRow{ID: "tasks", Kind: "builtin", Title: "Tasks", Working: 7},
	}, false, false, false, pal)
	if row := chromeRowText(a.screen, 2, 22); strings.Contains(row, "7") {
		t.Fatalf("expected working count badge hidden when ui.side_tabs_badges=false, got %q", row)
	}
}
