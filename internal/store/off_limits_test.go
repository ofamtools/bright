package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedingAddsFactsToProgramsAndKeepsWhatIsThere(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Create(ctx, "harness", "claude", map[string]any{"title": "Mine", "binary": "claude", "brand": "", "model": "opus"}); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "harness", ID: "claude"})
	if err != nil || rec.StringProp("brand") != "" || rec.StringProp("online") != "yes" || rec.StringProp("model") != "opus" {
		t.Errorf("%+v %v", rec.Props, err)
	}
	if list, err := st.OffLimits(ctx); err != nil || !list.Empty() || list.Note() != "" {
		t.Errorf("a new list is not empty: %v %v", list.Entries(), err)
	}
}
