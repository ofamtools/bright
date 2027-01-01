package store

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestArchivePreservesDataRelationsAndUndo(t *testing.T) {
	t.Parallel()
	ctx := ByUser(context.Background())
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	task, err := st.Create(ctx, "task", "task-arch-1", map[string]any{
		"title":  "Archive me safely",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := st.Relate(ctx, task.Ref(), "tagged", domain.Ref{Kind: "tag", ID: "tag-urgent"}, nil); err != nil {
		t.Fatalf("relate: %v", err)
	}

	// Archive sets ordinary inspectable properties and hides from default active lists.
	archived, err := st.Archive(ctx, task.Ref())
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if !archived.BoolProp("archived") {
		t.Fatalf("expected archived=true, got %+v", archived.Props)
	}
	if archived.StringProp("archivedAt") == "" {
		t.Fatalf("expected archivedAt timestamp set")
	}

	// Direct Get and relations are 100% preserved.
	got, err := st.Get(ctx, task.Ref())
	if err != nil {
		t.Fatalf("Get archived record: %v", err)
	}
	if got.Title() != "Archive me safely" {
		t.Fatalf("unexpected title %q", got.Title())
	}
	rels, err := st.Related(ctx, task.Ref(), "tagged")
	if err != nil || len(rels) != 1 || rels[0].To.ID != "tag-urgent" {
		t.Fatalf("expected relations preserved on archive, got %+v err=%v", rels, err)
	}

	// Default List excludes archived; IncludeArchived and explicit archived=true filter include it.
	active, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		t.Fatalf("list active: %v", err)
	}
	for _, r := range active {
		if r.ID == task.ID {
			t.Fatalf("archived task should not appear in default active list")
		}
	}
	withArch, err := st.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if err != nil {
		t.Fatalf("list includeArchived: %v", err)
	}
	found := false
	for _, r := range withArch {
		if r.ID == task.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("archived task should appear with IncludeArchived=true")
	}
	onlyArch, err := st.List(ctx, domain.Query{Kind: "task", Filters: map[string]string{"archived": "true"}})
	if err != nil || len(onlyArch) != 1 || onlyArch[0].ID != task.ID {
		t.Fatalf("expected explicit archived=true filter to return archived task, got %+v err=%v", onlyArch, err)
	}

	// CountByKind excludes archived by default, includes with includeArchived=true.
	activeCounts, err := st.CountByKind(ctx)
	if err != nil {
		t.Fatalf("count active: %v", err)
	}
	allCounts, err := st.CountByKindOptions(ctx, true)
	if err != nil {
		t.Fatalf("count all: %v", err)
	}
	if allCounts["task"] != activeCounts["task"]+1 {
		t.Fatalf("expected allCounts[task]=%d to be activeCounts[task]+1 (%d)", allCounts["task"], activeCounts["task"])
	}

	// ResolveRef still resolves archived records by human title for restore/show.
	resolved, err := st.ResolveRef(ctx, "task", "Archive me safely")
	if err != nil || resolved.ID != task.ID {
		t.Fatalf("expected ResolveRef to find archived task by title, got %+v err=%v", resolved, err)
	}

	// Undo restores the record out of archived state immediately.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	restored, err := st.Get(ctx, task.Ref())
	if err != nil {
		t.Fatalf("get after undo: %v", err)
	}
	if restored.BoolProp("archived") {
		t.Fatalf("expected Undo to restore archived=false, got %+v", restored.Props)
	}

	// Archive again then Unarchive explicitly.
	if _, err := st.Archive(ctx, task.Ref()); err != nil {
		t.Fatalf("re-archive: %v", err)
	}
	unarch, err := st.Unarchive(ctx, task.Ref())
	if err != nil {
		t.Fatalf("unarchive: %v", err)
	}
	if unarch.BoolProp("archived") {
		t.Fatalf("expected Unarchive to clear archived flag")
	}
}
