package dispatch

import (
	"context"
	"strings"
	"testing"

	"bright/internal/catalog"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// TestUnfinishedActionsSaySo has nothing to look at when all are built.
func TestUnfinishedActionsSaySo(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := New(st, catalog.NewDefault(), nil, pipeline.NewEngine(st, nil, nil))
	for _, spec := range catalog.NewDefault().All() {
		if spec.NotBuilt != strings.HasPrefix(spec.Title, "Not built yet: ") {
			t.Errorf("the title of %s is %q", spec.ID, spec.Title)
		}
		if !spec.NotBuilt {
			continue
		}
		if _, err := d.Execute(ctx, spec.ID, map[string]any{"id": "Release"}); err == nil || !strings.Contains(err.Error(), spec.ID+" is not built yet") {
			t.Errorf("%s answers %v", spec.ID, err)
		}
	}
	if _, err := st.Create(ctx, "pipeline", "p", map[string]any{"title": "Laundry"}); err != nil {
		t.Fatal(err)
	}
	for id, args := range map[string]map[string]any{
		"pipeline.run":           {"id": "p", "values": map[string]any{"file": "a.txt"}},
		"pipeline.complete_step": {"answer": "clean"},
	} {
		if _, err := d.Execute(ctx, id, args); err == nil || !strings.Contains(err.Error(), "not built yet") {
			t.Errorf("%s answers %v", id, err)
		}
	}
}
