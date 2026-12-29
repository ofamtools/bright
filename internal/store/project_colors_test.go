package store

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

func TestUniqueProjectColorsOnCreate(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	auto := domain.ProjectAutoColors()
	if len(auto) < 12 {
		t.Fatalf("expected at least 12 automatic project colors, got %d", len(auto))
	}

	pal := render.DefaultPalette()
	for _, name := range auto {
		col := pal.SemanticColor(name)
		if col == pal.Focus || col == pal.FocusBg || col == pal.NoProject {
			t.Fatalf("automatic color %q collides with focus or no-project warning color", name)
		}
		if name == "orange" || name == "focus" || name == "noProject" {
			t.Fatalf("automatic color list must exclude %q", name)
		}
	}

	// Creating len(auto) projects without explicit color assigns every color once, uniquely.
	seen := map[string]bool{}
	var first domain.Record
	for i := range len(auto) {
		rec, err := st.Create(ctx, "project", "", map[string]any{"title": fmt.Sprintf("Proj %d", i)})
		if err != nil {
			t.Fatalf("create project %d: %v", i, err)
		}
		if i == 0 {
			first = rec
		}
		col := rec.StringProp("color")
		if col == "" || seen[col] {
			t.Fatalf("project %d got duplicate or empty color %q (seen=%v)", i, col, seen)
		}
		seen[col] = true
	}

	// Next project wraps to the least-used color (first in palette order when tied at 1).
	extra, err := st.Create(ctx, "project", "", map[string]any{"title": "Proj Wrap"})
	if err != nil {
		t.Fatalf("create wrap project: %v", err)
	}
	if extra.StringProp("color") != auto[0] {
		t.Fatalf("wrap color = %q, want %q", extra.StringProp("color"), auto[0])
	}

	// Explicit color is honored and never overwritten; existing projects stay unchanged.
	explicit, err := st.Create(ctx, "project", "", map[string]any{"title": "Explicit", "color": "rose"})
	if err != nil {
		t.Fatalf("create explicit project: %v", err)
	}
	if explicit.StringProp("color") != "rose" {
		t.Fatalf("explicit color = %q, want rose", explicit.StringProp("color"))
	}
	reloadedFirst, _ := st.Get(ctx, first.Ref())
	if reloadedFirst.StringProp("color") != first.StringProp("color") {
		t.Fatalf("existing project color changed from %q to %q", first.StringProp("color"), reloadedFirst.StringProp("color"))
	}

	// Seeded ui.project_colors setting defaults to true, and noun:project color enum has all options.
	setting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.project_colors"})
	if err != nil {
		t.Fatalf("setting ui.project_colors missing: %v", err)
	}
	if !setting.BoolProp("value") {
		t.Fatalf("ui.project_colors default = %v, want true", setting.Props["value"])
	}
	nounRec, _ := st.Get(ctx, domain.Ref{Kind: "noun", ID: "project"})
	propSpec, ok := nounRec.NounSchema().PropertySpec("color")
	if !ok || len(propSpec.Options) < 12 || !slices.Contains(propSpec.Options, "jade") {
		t.Fatalf("noun:project color enum options unexpected: %+v", propSpec)
	}
}
