package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestSeedUpgradesArchiveMergedLaneBindingWhen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("initial Seed: %v", err)
	}

	ref := domain.Ref{Kind: "binding", ID: "spec.lane.archive_finished"}
	// Simulate an older database where spec.lane.archive_finished was seeded before Lanes split out.
	if _, err := st.SetProperty(ctx, ref, "when", "page==pipelines"); err != nil {
		t.Fatalf("downgrade when: %v", err)
	}

	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("re-Seed: %v", err)
	}
	got, err := st.Get(ctx, ref)
	if err != nil {
		t.Fatalf("get binding: %v", err)
	}
	if want := "page==lanes || page==pipelines"; got.StringProp("when") != want {
		t.Fatalf("spec.lane.archive_finished when = %q, want %q", got.StringProp("when"), want)
	}

	// Custom user-edited when must NOT be overwritten on subsequent seeds.
	if _, err := st.SetProperty(ctx, ref, "when", "page==lanes"); err != nil {
		t.Fatalf("set custom when: %v", err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("re-Seed with custom when: %v", err)
	}
	got, err = st.Get(ctx, ref)
	if err != nil {
		t.Fatalf("get custom binding: %v", err)
	}
	if got.StringProp("when") != "page==lanes" {
		t.Fatalf("custom when was overwritten: got %q, want %q", got.StringProp("when"), "page==lanes")
	}
}
