package store

import (
	"context"
	"errors"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestRelinkRenameCascadesRelationsPropsAndHistory(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	parent, err := st.Create(ctx, "task", "task-old", map[string]any{
		"title":  "Parent Relink Target",
		"status": "in_progress",
		"notes":  "preserve-me",
	})
	if err != nil {
		t.Fatalf("create parent task: %v", err)
	}
	child, err := st.Create(ctx, "task", "task-child", map[string]any{
		"title":    "Child Task",
		"parentId": "task-old",
	})
	if err != nil {
		t.Fatalf("create child task: %v", err)
	}
	pane, err := st.Create(ctx, "pane", "pane-1", map[string]any{
		"title":  "Worker Pane",
		"taskId": "task-old",
	})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}
	// Another pane whose parentId happens to share the string "task-old" must NOT be mutated
	// because a pane's parentId points to kind "pane", not kind "task".
	unrelatedPane, err := st.Create(ctx, "pane", "pane-unrelated", map[string]any{
		"title":    "Unrelated Pane",
		"parentId": "task-old",
	})
	if err != nil {
		t.Fatalf("create unrelated pane: %v", err)
	}
	lane, err := st.Create(ctx, "lane", "lane-1", map[string]any{
		"title":  "Feature Lane",
		"taskId": "task-old",
		"paneId": "pane-1",
	})
	if err != nil {
		t.Fatalf("create lane: %v", err)
	}
	doc, err := st.Create(ctx, "document", "doc-1", map[string]any{
		"title":     "Design Doc",
		"targetRef": "task:task-old",
		"taskIds":   []string{"task-old", "task-child"},
	})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// Add explicit manual relations both incoming and outgoing on task-old.
	if _, err := st.Relate(ctx, child.Ref(), "child_of", parent.Ref(), nil); err != nil {
		t.Fatalf("relate child_of: %v", err)
	}
	if _, err := st.Relate(ctx, parent.Ref(), "tracks", lane.Ref(), map[string]any{"source": "manual"}); err != nil {
		t.Fatalf("relate tracks: %v", err)
	}

	oldRef := domain.Ref{Kind: "task", ID: "task-old"}
	newRef := domain.Ref{Kind: "task", ID: "task-new"}

	res, err := st.Relink(ctx, oldRef, newRef)
	if err != nil {
		t.Fatalf("Relink: %v", err)
	}
	if res.OldRef != oldRef || res.NewRef != newRef {
		t.Fatalf("RelinkResult refs = %+v, want %s -> %s", res, oldRef, newRef)
	}
	if res.RelationsUpdated < 2 {
		t.Fatalf("RelationsUpdated = %d, want >= 2", res.RelationsUpdated)
	}
	if res.RecordsUpdated != 4 {
		t.Fatalf("RecordsUpdated = %d, want 4 (child, pane, lane, doc)", res.RecordsUpdated)
	}

	// Old ref is gone; new ref preserves all props and CreatedAt.
	if _, err := st.Get(ctx, oldRef); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected oldRef ErrNotFound, got %v", err)
	}
	moved, err := st.Get(ctx, newRef)
	if err != nil {
		t.Fatalf("get newRef: %v", err)
	}
	if moved.StringProp("title") != "Parent Relink Target" || moved.StringProp("notes") != "preserve-me" {
		t.Fatalf("moved record props not preserved: %+v", moved.Props)
	}
	if !moved.CreatedAt.Equal(parent.CreatedAt) {
		t.Fatalf("CreatedAt changed: got %v, want %v", moved.CreatedAt, parent.CreatedAt)
	}

	// Relations table has zero remaining edges touching oldRef, and preserves manual edges on newRef.
	oldRels, err := st.Related(ctx, oldRef, "")
	if err != nil || len(oldRels) != 0 {
		t.Fatalf("expected 0 relations on oldRef, got %d (err=%v)", len(oldRels), err)
	}
	newRels, err := st.Related(ctx, newRef, "")
	if err != nil {
		t.Fatalf("Related(newRef): %v", err)
	}
	foundChildOf, foundTracks := false, false
	for _, rel := range newRels {
		if rel.From == child.Ref() && rel.Edge == "child_of" && rel.To == newRef {
			foundChildOf = true
		}
		if rel.From == newRef && rel.Edge == "tracks" && rel.To == lane.Ref() {
			foundTracks = true
		}
	}
	if !foundChildOf || !foundTracks {
		t.Fatalf("missing cascaded manual relations on newRef: child_of=%v tracks=%v rels=%+v", foundChildOf, foundTracks, newRels)
	}

	// Cascaded record properties updated accurately.
	gotChild, _ := st.Get(ctx, child.Ref())
	if gotChild.StringProp("parentId") != "task-new" {
		t.Fatalf("child.parentId = %q, want task-new", gotChild.StringProp("parentId"))
	}
	gotPane, _ := st.Get(ctx, pane.Ref())
	if gotPane.StringProp("taskId") != "task-new" {
		t.Fatalf("pane.taskId = %q, want task-new", gotPane.StringProp("taskId"))
	}
	gotLane, _ := st.Get(ctx, lane.Ref())
	if gotLane.StringProp("taskId") != "task-new" {
		t.Fatalf("lane.taskId = %q, want task-new", gotLane.StringProp("taskId"))
	}
	gotDoc, _ := st.Get(ctx, doc.Ref())
	if gotDoc.StringProp("targetRef") != "task:task-new" {
		t.Fatalf("doc.targetRef = %q, want task:task-new", gotDoc.StringProp("targetRef"))
	}
	gotTaskIDs := domain.Strings(gotDoc.Props["taskIds"])
	if len(gotTaskIDs) != 2 || gotTaskIDs[0] != "task-new" || gotTaskIDs[1] != "task-child" {
		t.Fatalf("doc.taskIds = %v, want [task-new task-child]", gotTaskIDs)
	}

	// Unrelated pane's parentId (kind=pane) must remain untouched.
	gotUnrelated, _ := st.Get(ctx, unrelatedPane.Ref())
	if gotUnrelated.StringProp("parentId") != "task-old" {
		t.Fatalf("unrelated pane.parentId mutated to %q, want task-old", gotUnrelated.StringProp("parentId"))
	}

	// Audit ChangeSet recorded in RecordHistory for newRef.
	hist, err := st.RecordHistory(ctx, newRef, 10)
	if err != nil {
		t.Fatalf("RecordHistory: %v", err)
	}
	if len(hist) == 0 {
		t.Fatal("expected at least 1 ChangeSet in RecordHistory for newRef")
	}
	foundIDDiff := false
	for _, fc := range hist[0].Changes {
		if fc.Field == "id" && fc.Before == "task-old" && fc.After == "task-new" {
			foundIDDiff = true
		}
	}
	if !foundIDDiff {
		t.Fatalf("expected id field diff in ChangeSet, got %+v", hist[0].Changes)
	}

	// Search locates the moved record cleanly.
	hits, err := st.List(ctx, domain.Query{Kind: "task", Search: "Parent Relink Target"})
	if err != nil || len(hits) != 1 || hits[0].ID != "task-new" {
		t.Fatalf("search after relink = %+v (err=%v), want task-new", hits, err)
	}
}

func TestRelinkChangeKindCascadesQualifiedRefsAndHistory(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	orig, err := st.Create(ctx, "note", "note-1", map[string]any{
		"title": "Scratch Architecture Note",
	})
	if err != nil {
		t.Fatalf("create note: %v", err)
	}
	link, err := st.Create(ctx, "link", "link-1", map[string]any{
		"title":      "Ref Link",
		"targetRef":  "note:note-1",
		"targetKind": "note",
		"targetId":   "note-1",
	})
	if err != nil {
		t.Fatalf("create link: %v", err)
	}
	if _, err := st.Relate(ctx, link.Ref(), "points_to", orig.Ref(), nil); err != nil {
		t.Fatalf("relate: %v", err)
	}

	newRef := domain.Ref{Kind: "document", ID: "doc-arch"}
	res, err := st.Relink(ctx, orig.Ref(), newRef)
	if err != nil {
		t.Fatalf("Relink across kinds: %v", err)
	}
	if res.RelationsUpdated != 1 || res.RecordsUpdated != 1 {
		t.Fatalf("unexpected counts: %+v", res)
	}

	gotLink, _ := st.Get(ctx, link.Ref())
	if gotLink.StringProp("targetRef") != "document:doc-arch" {
		t.Fatalf("link.targetRef = %q, want document:doc-arch", gotLink.StringProp("targetRef"))
	}
	if gotLink.StringProp("targetKind") != "document" || gotLink.StringProp("targetId") != "doc-arch" {
		t.Fatalf("link targetKind/targetId = %q/%q, want document/doc-arch", gotLink.StringProp("targetKind"), gotLink.StringProp("targetId"))
	}

	rels, err := st.Related(ctx, newRef, "points_to")
	if err != nil || len(rels) != 1 || rels[0].To != newRef {
		t.Fatalf("expected points_to relation on %s, got %+v (err=%v)", newRef, rels, err)
	}

	hist, err := st.RecordHistory(ctx, newRef, 5)
	if err != nil || len(hist) == 0 {
		t.Fatalf("expected history ChangeSet on %s, got %d (err=%v)", newRef, len(hist), err)
	}
	seenKind, seenID := false, false
	for _, fc := range hist[0].Changes {
		if fc.Field == "kind" && fc.Before == "note" && fc.After == "document" {
			seenKind = true
		}
		if fc.Field == "id" && fc.Before == "note-1" && fc.After == "doc-arch" {
			seenID = true
		}
	}
	if !seenKind || !seenID {
		t.Fatalf("expected kind and id diffs in ChangeSet, got %+v", hist[0].Changes)
	}
}

func TestRelinkValidationAndCollision(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	a, err := st.Create(ctx, "task", "task-a", map[string]any{"title": "Task A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.Create(ctx, "task", "task-b", map[string]any{"title": "Task B"})
	if err != nil {
		t.Fatal(err)
	}

	// Missing source returns ErrNotFound.
	if _, err := st.Relink(ctx, domain.Ref{Kind: "task", ID: "missing"}, domain.Ref{Kind: "task", ID: "task-c"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing source, got %v", err)
	}

	// Collision returns ErrAlreadyExists and leaves store unchanged.
	if _, err := st.Relink(ctx, a.Ref(), b.Ref()); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists on collision, got %v", err)
	}
	if _, err := st.Get(ctx, a.Ref()); err != nil {
		t.Fatalf("source record should still exist after collision: %v", err)
	}

	// Same ref is an idempotent no-op.
	res, err := st.Relink(ctx, a.Ref(), a.Ref())
	if err != nil {
		t.Fatalf("idempotent Relink: %v", err)
	}
	if res.RelationsUpdated != 0 || res.RecordsUpdated != 0 {
		t.Fatalf("expected 0 updates for no-op relink, got %+v", res)
	}

	// Empty refs are rejected.
	if _, err := st.Relink(ctx, domain.Ref{}, domain.Ref{Kind: "task", ID: "x"}); err == nil {
		t.Fatal("expected error for empty oldRef")
	}
	if _, err := st.Relink(ctx, a.Ref(), domain.Ref{Kind: "task", ID: ""}); err == nil {
		t.Fatal("expected error for empty newRef ID")
	}
}
