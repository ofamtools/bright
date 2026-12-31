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

// Agents read the same list that the owner sees.
func TestPageTabsAreReadableByAgents(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MABUCHII_PANE_ID", "")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	for _, slug := range []string{"audit", "roadmap"} {
		if _, err := d.Execute(ctx, "page.create", map[string]any{"title": slug, "slug": slug, "body": "# " + slug}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Execute(ctx, "page.pin", map[string]any{"page": "page:roadmap"}); err != nil {
		t.Fatal(err)
	}
	if err := st.KeepChosen(ctx, "ui.side_tabs_wide", "folded"); err != nil {
		t.Fatal(err)
	}
	res, err := d.Execute(ctx, "page.tabs", nil)
	if err != nil {
		t.Fatal(err)
	}
	list, ok := res.Data.(pageTabList)
	if !ok || list.Place != "side" || list.Wide != "folded" || list.Middle != "folded" || list.Small != "hidden" {
		t.Fatalf("page.tabs answered %+v", res.Data)
	}
	for _, row := range list.Tabs {
		if row.ID == "roadmap" {
			t.Fatal("custom pin appeared before the section was enabled")
		}
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SideNavCustomPagesSetting}, "value", "pinned_only"); err != nil {
		t.Fatal(err)
	}
	list, err = d.pageTabs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range list.Tabs {
		if row.Kind != "page" {
			continue
		}
		got = append(got, row.Group+" "+row.ID+" "+row.Sign)
	}
	if text := strings.Join(got, ", "); text != "new audit new, pinned roadmap new" {
		t.Errorf("the last rows are %q", text)
	}
}

func TestPageVisibilityAndPinsAreIndependent(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MABUCHII_PANE_ID", "")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.PageOwnOrderSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "page", "roadmap", map[string]any{"title": "Roadmap", "body": "keep me"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"focus", "undo_tree", "page:roadmap"} {
		for _, action := range []string{"page.pin", "page.hide", "page.show", "page.unpin"} {
			if _, err := d.Execute(ctx, action, map[string]any{"page": name}); err != nil {
				t.Fatalf("%s %s: %v", action, name, err)
			}
			pinned := slices.Contains(domain.PinTokens(d.store.SettingString(ctx, "ui.pinned_pages", "")), name)
			hidden := slices.Contains(domain.PinTokens(d.store.SettingString(ctx, domain.HiddenPagesSetting, "")), name)
			switch name {
			case "undo_tree":
				hidden = !d.store.SettingBool(ctx, domain.UndoTreePageSetting, true)
			case "page:roadmap":
				rec, err := st.Get(ctx, domain.Ref{Kind: "page", ID: "roadmap"})
				if err != nil || rec.StringProp("body") != "keep me" {
					t.Fatalf("lost page after %s: %v", action, err)
				}
				pinned, hidden = rec.BoolProp("pinned"), rec.BoolProp("hidden")
			}
			if pinned != (action != "page.unpin") || hidden != (action == "page.hide") {
				t.Fatalf("%s %s: pinned %t, hidden %t", action, name, pinned, hidden)
			}
		}
	}
}
