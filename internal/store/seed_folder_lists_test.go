package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestOlderDatabaseLearnsThatDirsAreFolders(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Create(ctx, "noun", "project", map[string]any{"title": "Projects", "properties": []any{
		map[string]any{"name": "dirs", "type": "json"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "project"})
	if err != nil {
		t.Fatal(err)
	}
	project := domain.Record{Kind: "project", Props: map[string]any{"dirs": []any{"/a", "/b"}}}
	if got := rec.NounSchema().PathsOf(project); len(got) != 2 || got[0].Path != "/a" {
		t.Fatalf("places %+v", got)
	}
}
