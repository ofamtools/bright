package dispatch

import (
	"context"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestNounMissingActionAndAutoTailorViaDispatch(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	disp := New(st, catalog.NewDefault(), nil, nil)

	// Sync creates Tailor every noun root and entries for existing nouns.
	if _, err := disp.Execute(ctx, "noun.sync_tailors", map[string]any{}); err != nil {
		t.Fatalf("noun.sync_tailors: %v", err)
	}
	// Defining a brand-new noun automatically gets its tailor task and lane.
	if _, err := disp.Execute(ctx, "noun.define", map[string]any{
		"kind": "bookmark", "plural": "Bookmarks", "icon": "⚑", "color": "amber",
	}); err != nil {
		t.Fatalf("noun.define: %v", err)
	}

	// Add a missing action on the new noun via dispatch.
	res, err := disp.Execute(ctx, "noun.missing_action", map[string]any{
		"kind": "bookmark", "title": "Open bookmark in browser", "details": "Default enter should launch the URL",
	})
	if err != nil {
		t.Fatalf("noun.missing_action: %v", err)
	}
	wish, ok := res.Data.(domain.Record)
	if !ok || wish.Kind != "task" {
		t.Fatalf("expected task record in result, got %#v", res.Data)
	}
	if wish.StringProp(domain.TailorNounKindProp) != "bookmark" || !wish.HasTag(domain.MissingActionTag) {
		t.Fatalf("unexpected wish props: %#v", wish.Props)
	}
	if wish.StringProp("parentId") == "" {
		t.Fatalf("expected wish to be attached under bookmark's tailor task")
	}
}
