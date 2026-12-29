package store

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestArchiveBatchPreservesOrderAndSingleUndoRestoresAll(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	r1, _ := st.Create(ctx, "lane", "leaf-1", map[string]any{"title": "Leaf 1", "parentId": "root-1"})
	r2, _ := st.Create(ctx, "lane", "leaf-2", map[string]any{"title": "Leaf 2", "parentId": "root-1"})
	r3, _ := st.Create(ctx, "lane", "root-1", map[string]any{"title": "Root 1"})

	archived, err := st.ArchiveBatch(ctx, []domain.Ref{r1.Ref(), r2.Ref(), r3.Ref()})
	if err != nil {
		t.Fatalf("ArchiveBatch: %v", err)
	}
	if len(archived) != 3 {
		t.Fatalf("archived len = %d, want 3", len(archived))
	}
	gotOrder := []string{archived[0].ID, archived[1].ID, archived[2].ID}
	wantOrder := []string{"leaf-1", "leaf-2", "root-1"}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("archived order = %v, want %v", gotOrder, wantOrder)
	}
	for _, ref := range []domain.Ref{r1.Ref(), r2.Ref(), r3.Ref()} {
		rec, err := st.Get(ctx, ref)
		if err != nil || !rec.BoolProp("archived") {
			t.Fatalf("expected %s archived, got %+v err=%v", ref, rec, err)
		}
	}

	// One Undo() must restore all 3 records in the batch at once.
	msg, err := st.Undo(ctx)
	if err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if msg == "" {
		t.Fatalf("expected non-empty undo message")
	}
	for _, ref := range []domain.Ref{r1.Ref(), r2.Ref(), r3.Ref()} {
		rec, err := st.Get(ctx, ref)
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("expected %s unarchived after single Undo, got archived=%v err=%v", ref, rec.BoolProp("archived"), err)
		}
	}
}
