package store

import (
	"context"
	"testing"

	"bright/internal/domain"
)

// TestDefaultKnowsAllThatIsSeeded: what is missing in Default can not be told from a wrong name.
func TestDefaultKnowsAllThatIsSeeded(t *testing.T) {
	ctx := context.Background()
	all, err := Builtins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for kind, items := range map[string][]domain.Builtin{"noun": all.Nouns, "setting": all.Settings, "binding": all.Keys} {
		for _, it := range items {
			if _, ok := Default(domain.Ref{Kind: kind, ID: it.ID}); !ok {
				t.Errorf("%s %s is seeded, and Default does not know it", kind, it.ID)
			}
		}
	}
}
