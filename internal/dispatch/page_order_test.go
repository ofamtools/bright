package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/store"
)

// An agent orders the pages by name, and gets an answer it can use when a name is wrong.
func TestPageOrderForAgents(t *testing.T) {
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
	for _, step := range []struct {
		action string
		args   map[string]any
		want   string // of the answer, or of the error
	}{
		{"page.move", map[string]any{"page": "work", "after": "Feed"}, "Work is under Feed, now g 4"},
		{"page.move", map[string]any{"page": "Wrok", "top": true}, "The list has: Focus, By pane, Feed, Work"},
		{"page.move", map[string]any{"page": "Work"}, "say where"},
		{"page.group", map[string]any{"name": "Daily", "pages": "Today, Tasks"}, "Daily is under"},
		{"page.move", map[string]any{"page": "Data", "group": "daily"}, "Data is under Tasks"},
		{"page.group", map[string]any{"name": "Every day", "rename": "Daily"}, "Daily is now Every day"},
		{"page.hide", map[string]any{"page": "Data"}, "Data is hidden"},
		{"page.unhide", map[string]any{"page": "Data"}, "Data is under Tasks"},
		{"page.unhide", map[string]any{"page": "Files"}, "Files is first in Pinned"},
		{"page.ungroup", map[string]any{"group": "Every day"}, "is gone"},
		{"page.take_back", nil, "nothing"}, // these were not the owner's
		{"page.order", map[string]any{"reset": true}, "own order"},
	} {
		res, err := d.Execute(ctx, step.action, step.args)
		got := res.Message
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, step.want) {
			t.Fatalf("%s %v: %q, want %q", step.action, step.args, got, step.want)
		}
	}
}
