package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestOlderDatabaseLearnsWhichPathsAreFilesAndFolders(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for noun, props := range map[string][]any{
		"project":  {map[string]any{"name": "cwd", "type": "path", "label": "Home"}},
		"document": {map[string]any{"name": "path", "type": "text"}}, // the user's own choice
	} {
		if _, err := st.Create(ctx, "noun", noun, map[string]any{"title": noun, "properties": props}); err != nil {
			t.Fatal(err)
		}
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		noun, prop string
		typ        domain.PropertyType
	}{
		{"project", "cwd", domain.PropDir}, {"document", "path", domain.PropText}, {"file", "path", domain.PropFile},
		{"dir", "dirname", domain.PropDir}, {"context", "path", domain.PropPath}, {"run", "worktreePath", domain.PropDir},
	} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: want.noun})
		if err != nil {
			t.Fatal(err)
		}
		spec, ok := rec.NounSchema().PropertySpec(want.prop)
		if !ok || spec.Type != want.typ {
			t.Errorf("%s.%s is %q, want %q", want.noun, want.prop, spec.Type, want.typ)
		}
		if want.noun == "project" && spec.Label != "Home" {
			t.Errorf("the label became %q", spec.Label)
		}
	}
}
