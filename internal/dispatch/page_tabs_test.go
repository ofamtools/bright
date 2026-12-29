package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Agents read the same list that the owner sees.
func TestPageTabsAreReadableByAgents(t *testing.T) {
	ctx := context.Background()
	t.Setenv("BRIGHT_PANE_ID", "")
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
	if _, err := st.Patch(ctx, domain.Ref{Kind: "page", ID: "roadmap"}, map[string]any{"pinned": true}); err != nil {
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
	var got []string
	for _, row := range list.Tabs[len(list.Tabs)-2:] {
		got = append(got, row.Group+" "+row.ID+" "+row.Sign)
	}
	if text := strings.Join(got, ", "); text != "new audit new, pinned roadmap new" {
		t.Errorf("the last rows are %q", text)
	}
}
