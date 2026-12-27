package store

import (
	"context"
	"testing"

	"bright/internal/domain"
)

// TestFieldsOfRunsComeToOldData takes a saved noun without them, with a field of the owner.
func TestFieldsOfRunsComeToOldData(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Create(ctx, "noun", "step", map[string]any{"title": "My steps", "properties": []any{map[string]any{"name": "mood", "type": "string"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "noun", "pipeline", map[string]any{"title": "Pipelines", "properties": []any{map[string]any{"name": "runs", "type": "enum", "description": runsHelpOld}}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := SeedDefaults(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	pipe, _ := s.Get(ctx, domain.Ref{Kind: "noun", ID: "pipeline"})
	if spec, _ := pipe.NounSchema().PropertySpec("runs"); spec.Description != runsHelp {
		t.Errorf("runs is explained as %q", spec.Description)
	}
	step, _ := s.Get(ctx, domain.Ref{Kind: "noun", ID: "step"})
	names := map[string]int{}
	for _, p := range step.NounSchema().Properties {
		names[p.Name]++
	}
	if step.Title() != "My steps" || names["mood"] != 1 {
		t.Errorf("the owner's own noun changed: %q %v", step.Title(), names)
	}
	for _, spec := range runProperties()["step"] {
		if names[spec.Name] != 1 {
			t.Errorf("%s is there %d times", spec.Name, names[spec.Name])
		}
	}
}
