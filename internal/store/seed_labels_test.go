package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// An existing database gets the new name of a key, unless the owner gave it another one.
func TestSeedingRenamesOnlyUntouchedLabels(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ref := domain.Ref{Kind: "binding", ID: "spec.pane.switch_workspace"}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for stored, want := range map[string]string{"workspace": "task panes", "my panes": "my panes"} {
		if _, err := st.SetProperty(ctx, ref, "label", stored); err != nil {
			t.Fatal(err)
		}
		if err := SeedDefaults(ctx, st); err != nil {
			t.Fatal(err)
		}
		if rec, _ := st.Get(ctx, ref); rec.StringProp("label") != want {
			t.Errorf("label %q became %q, want %q", stored, rec.StringProp("label"), want)
		}
	}
}
