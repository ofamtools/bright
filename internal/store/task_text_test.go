package store

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestLongTitlePatchKeepsExistingBody(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	long := strings.Repeat("renamed ", 15) + "end"
	for body, want := range map[string]string{"my exact words": "my exact words", "": long} {
		tk, err := st.Create(ctx, "task", "", map[string]any{"title": "Summary", "body": body})
		if err != nil {
			t.Fatal(err)
		}
		got, err := st.SetProperty(ctx, tk.Ref(), "title", long)
		if err != nil {
			t.Fatal(err)
		}
		if got.StringProp("body") != want || got.StringProp("title") != domain.CompactTaskTitle(long) {
			t.Errorf("body %q: got title=%q body=%q", body, got.StringProp("title"), got.StringProp("body"))
		}
	}
}
