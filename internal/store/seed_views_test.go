package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// Seeding installs the built-in views and makes task.show the task noun's page. After
// that it refreshes a copy that still holds what an older version seeded, and never
// touches a copy that was edited or a noun's own choice.
func TestSeedingKeepsEditedViews(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seed := func() {
		t.Helper()
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	layout := func(id string) any {
		rec, err := st.Get(ctx, domain.Ref{Kind: "view", ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return rec.Props["layout"].(map[string]any)["show"]
	}
	seed()
	task, _ := st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if got := task.NounSchema().Views["show"]; got != "task.show" {
		t.Fatalf("noun:task views.show = %q, want task.show", got)
	}

	// An older version's copy: other content, with the mark of that content.
	old := map[string]any{"layout": map[string]any{"show": "line"}}
	rec, _ := st.Patch(ctx, domain.Ref{Kind: "view", ID: "record.show"}, old)
	st.Patch(ctx, rec.Ref(), map[string]any{"seeded": catalog.ViewMark(rec.Props)})
	// The owner's edit, and the owner's choice of another page for tasks.
	st.Patch(ctx, domain.Ref{Kind: "view", ID: "task.show"}, map[string]any{"layout": map[string]any{"show": "line"}})
	st.Patch(ctx, task.Ref(), map[string]any{"views": map[string]any{"show": "record.show"}})

	seed()
	if got := layout("record.show"); got != "stack" {
		t.Errorf("unedited built-in was not refreshed: layout.show = %v", got)
	}
	if got := layout("task.show"); got != "line" {
		t.Errorf("edited built-in was overwritten: layout.show = %v", got)
	}
	task, _ = st.Get(ctx, task.Ref())
	if got := task.NounSchema().Views["show"]; got != "record.show" {
		t.Errorf("noun:task views.show = %q, want the owner's record.show", got)
	}
}

// Existing stores that already seeded nouns and customized a noun's show view must gain
// newly added nounDefault views (task.dots, task.lanes) on upgrade without losing the
// owner's show choice, and subsequent seeds must keep any owner change to dots.
func TestSeedViewsUpgradesExistingStoreWithoutLosingChoices(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// Simulate a pre-step-2 database: owner chose record.show for tasks, and task.dots /
	// task.lanes do not exist yet.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "noun", ID: "task"}, map[string]any{
		"views": map[string]any{"show": "record.show"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"record.dots", "task.dots", "task.lanes"} {
		if err := st.Delete(ctx, domain.Ref{Kind: "view", ID: id}); err != nil {
			t.Fatal(err)
		}
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	noun, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatal(err)
	}
	views := noun.NounSchema().Views
	if views["show"] != "record.show" || views["dots"] != "task.dots" || views["lanes"] != "task.lanes" {
		t.Fatalf("noun:task views after upgrade = %v, want show=record.show dots=task.dots lanes=task.lanes", views)
	}

	// Once task.dots is installed, an owner choice for dots survives future SeedDefaults runs.
	if _, err := st.Patch(ctx, noun.Ref(), map[string]any{
		"views": map[string]any{"show": "record.show", "dots": "record.dots", "lanes": "task.lanes"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	noun, err = st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if got := noun.NounSchema().Views["dots"]; got != "record.dots" {
		t.Fatalf("owner's dots choice overwritten to %q", got)
	}
}
