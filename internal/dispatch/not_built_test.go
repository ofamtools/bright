package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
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
}
