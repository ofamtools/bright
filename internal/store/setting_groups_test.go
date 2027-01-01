package store

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/settings"
)

func TestOlderSettingsMoveToTheTenGroups(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setting := func(id string) domain.Ref { return domain.Ref{Kind: "setting", ID: id} }
	must(SeedDefaults(ctx, st))

	// Back to how an older version saved it: other groups, no pages, and a value of the user.
	for id := range allSettings() {
		_, err := st.Patch(ctx, setting(id), map[string]any{"category": "ui", "pages": nil})
		must(err)
	}
	for id, group := range map[string]string{"topics.model": "agents", "ui.theme": "my own", "ui.mouse": "system"} {
		_, err := st.Patch(ctx, setting(id), map[string]any{"category": group})
		must(err)
	}
	_, err = st.SetProperty(ctx, setting("ui.tasks_hub_split"), "value", false)
	must(err)
	_, err = st.Patch(ctx, domain.Ref{Kind: "noun", ID: "setting"}, map[string]any{"properties": []any{
		map[string]any{"name": "title", "type": "string"}, map[string]any{"name": "category", "type": "string"},
	}})
	must(err)
	must(st.Delete(ctx, domain.Ref{Kind: "seed", ID: "setting-groups-v1"}))
	must(SeedDefaults(ctx, st))

	for id, props := range allSettings() {
		rec, err := st.Get(ctx, setting(id))
		must(err)
		want := props["category"].(string)
		if own := map[string]string{"ui.theme": "my own", "ui.mouse": "system"}[id]; own != "" {
			want = own
		}
		if got := rec.StringProp("category"); got != want {
			t.Errorf("%s is in %q, want %q", id, got, want)
		}
		if domain.SettingCategoryOrder(props["category"].(string)) == len(domain.SettingCategories) {
			t.Errorf("%s comes in %q, which is none of the ten groups", id, props["category"])
		}
		if got := settings.DeclaredPages(rec); !slices.Equal(got, domain.Strings(props["pages"])) {
			t.Errorf("%s has the pages %q, want %q", id, got, props["pages"])
		}
	}
	if rec, err := st.Get(ctx, setting("ui.tasks_hub_split")); err != nil || rec.BoolProp("value") {
		t.Errorf("the value of the user is gone: %v, %v", rec.Props, err)
	}
	noun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "setting"})
	must(err)
	pages, _ := noun.NounSchema().PropertySpec("pages")
	category, _ := noun.NounSchema().PropertySpec("category")
	if pages.ListOf != "page" || len(category.Suggestions) != 10 {
		t.Errorf("noun:setting has pages %+v and category %+v", pages, category)
	}

	// The move happens once: what the user chooses afterwards stays.
	_, err = st.SetProperty(ctx, setting("ui.fps_cap"), "category", "ui")
	must(err)
	must(SeedDefaults(ctx, st))
	if rec, err := st.Get(ctx, setting("ui.fps_cap")); err != nil || rec.StringProp("category") != "ui" {
		t.Errorf("a later choice was undone: %v, %v", rec.Props, err)
	}
}
