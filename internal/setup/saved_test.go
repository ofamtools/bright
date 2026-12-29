package setup

import (
	"context"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/store"
)

func TestTagSelectsTheShortcutLinks(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for id, tags := range map[string][]string{"yes": {"tools", "Hub-AI"}, "near": {"hub-ai-lab"}, "no": nil} {
		if _, err := st.Create(ctx, "link", id, map[string]any{"title": id, "url": "~/" + id, "tags": tags}); err != nil {
			t.Fatal(err)
		}
	}
	plan := Saved(ctx, st).Shortcuts
	if len(plan.Links) != 1 || plan.Links[0].Title != "yes" || plan.Folder != "~/hub/ai/cli" {
		t.Fatalf("plan %+v", plan)
	}
}
