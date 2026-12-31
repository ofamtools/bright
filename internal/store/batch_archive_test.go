package store

import (
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestArchiveBatchPreservesOrderAndSingleUndoRestoresAll(t *testing.T) {
	ctx := ByUser(context.Background())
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

func TestArchiveBatchClearsTheMarkInTheSameStep(t *testing.T) {
	ctx := ByUser(context.Background())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	marked, _ := st.Create(ctx, "task", "marked", map[string]any{"title": "Marked", "marked": true})
	plain, _ := st.Create(ctx, "task", "plain", map[string]any{"title": "Plain"})
	before := number(t, st, `SELECT COUNT(*) FROM events`)

	archived, err := st.ArchiveBatch(ctx, []domain.Ref{marked.Ref(), plain.Ref()})
	if err != nil {
		t.Fatal(err)
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events`) - before; n != 2 {
		t.Errorf("%d events for two records", n)
	}
	saved, err := st.Get(ctx, marked.Ref())
	if err != nil || !saved.BoolProp("archived") || saved.BoolProp("marked") || archived[0].BoolProp("marked") {
		t.Errorf("saved %v, returned %v, %v", saved.Props, archived[0].Props, err)
	}
	if _, there := archived[1].Props["marked"]; there {
		t.Error("a record without a mark got the property")
	}

	if _, err := st.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	if back, err := st.Get(ctx, marked.Ref()); err != nil || back.BoolProp("archived") || !back.BoolProp("marked") {
		t.Errorf("after one undo: %v, %v", back.Props, err)
	}
}
