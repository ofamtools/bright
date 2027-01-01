package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMigrateChecklistItemsLosslessAndIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	cl, err := st.Create(ctx, "checklist", "cl-ship", map[string]any{
		"title":  "Ship Checklist",
		"states": []string{"open", "doing", "done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := st.Create(ctx, "project", "proj-bright", map[string]any{"title": "Mabuchii"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := st.Create(ctx, "document", "doc-notes", map[string]any{"title": "Release Notes"})
	if err != nil {
		t.Fatal(err)
	}

	createdAt := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	updatedAt := time.Date(2026, 11, 21, 15, 30, 0, 0, time.UTC).Format(time.RFC3339Nano)
	parentItem, err := st.Create(ctx, "checklist_item", "ci-root", map[string]any{
		"title":       "Prepare release",
		"body":        "Full release prep details",
		"checklistId": cl.ID,
		"projectId":   proj.ID,
		"state":       "doing",
		"order":       10,
		"level":       1,
		"tags":        []string{"release", "ops"},
		"starred":     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Patch(ctx, parentItem.Ref(), map[string]any{"createdAt": createdAt, "updatedAt": updatedAt}); err != nil {
		t.Fatal(err)
	}
	childItem, err := st.Create(ctx, "checklist_item", "ci-child", map[string]any{
		"title":       "Verify checksums",
		"checklistId": cl.ID,
		"parentId":    parentItem.ID,
		"state":       "done",
		"order":       20,
		"level":       2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, parentItem.Ref(), "references", doc.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, doc.Ref(), "mentions", childItem.Ref(), nil); err != nil {
		t.Fatal(err)
	}

	// First migration pass via MoveOn.
	if err := st.MoveOn(ctx); err != nil {
		t.Fatalf("first MoveOn: %v", err)
	}

	rootSrc, err := st.Get(ctx, parentItem.Ref())
	if err != nil {
		t.Fatal(err)
	}
	childSrc, err := st.Get(ctx, childItem.Ref())
	if err != nil {
		t.Fatal(err)
	}
	rootTaskID := rootSrc.StringProp(propMigratedToTaskID)
	childTaskID := childSrc.StringProp(propMigratedToTaskID)
	if rootTaskID == "" || childTaskID == "" {
		t.Fatalf("expected migratedToTaskId stamped on both items, got root=%q child=%q", rootTaskID, childTaskID)
	}

	rootTask, err := st.Get(ctx, domain.Ref{Kind: "task", ID: rootTaskID})
	if err != nil {
		t.Fatal(err)
	}
	if rootTask.StringProp("title") != "Prepare release" ||
		rootTask.StringProp("body") != "Full release prep details" ||
		rootTask.StringProp("checklistId") != cl.ID ||
		rootTask.StringProp("status") != "doing" ||
		rootTask.Props["order"] != nil ||
		rootTask.IntProp("level") != 1 ||
		!rootTask.BoolProp("starred") ||
		!slices.Contains(rootTask.Tags(), "release") ||
		rootTask.StringProp(propMigratedFromChecklistItem) != parentItem.ID {
		t.Fatalf("migrated root task mismatch: %+v", rootTask)
	}
	if gotOrder := st.ChecklistItemOrder(ctx, cl.ID); !slices.Equal(gotOrder, []string{rootTaskID, childTaskID}) {
		t.Fatalf("checklist itemOrder = %v, want [%s %s]", gotOrder, rootTaskID, childTaskID)
	}
	if rootTask.CreatedAt.UTC().Format(time.RFC3339Nano) != createdAt {
		t.Fatalf("rootTask createdAt = %s, want %s", rootTask.CreatedAt.UTC().Format(time.RFC3339Nano), createdAt)
	}

	childTask, err := st.Get(ctx, domain.Ref{Kind: "task", ID: childTaskID})
	if err != nil {
		t.Fatal(err)
	}
	if childTask.StringProp("parentId") != rootTaskID || childTask.StringProp("status") != "done" || childTask.IntProp("level") != 2 {
		t.Fatalf("migrated child task mismatch: %+v", childTask)
	}

	// Verify outgoing and incoming relations were re-pointed onto the new task refs.
	rootRels, err := st.Related(ctx, rootTask.Ref(), "")
	if err != nil {
		t.Fatal(err)
	}
	hasDocRef, hasChecklistRel := false, false
	for _, r := range rootRels {
		if r.From == rootTask.Ref() && r.Edge == "references" && r.To == doc.Ref() {
			hasDocRef = true
		}
		if r.From == rootTask.Ref() && r.Edge == "in_checklist" && r.To == cl.Ref() {
			hasChecklistRel = true
		}
	}
	if !hasDocRef || !hasChecklistRel {
		t.Fatalf("missing re-pointed relations on rootTask (doc=%v checklist=%v): %+v", hasDocRef, hasChecklistRel, rootRels)
	}

	childRels, err := st.Related(ctx, childTask.Ref(), "")
	if err != nil {
		t.Fatal(err)
	}
	hasIncoming, hasChildOf := false, false
	for _, r := range childRels {
		if r.From == doc.Ref() && r.Edge == "mentions" && r.To == childTask.Ref() {
			hasIncoming = true
		}
		if r.From == childTask.Ref() && r.Edge == "child_of" && r.To == rootTask.Ref() {
			hasChildOf = true
		}
	}
	if !hasIncoming || !hasChildOf {
		t.Fatalf("missing re-pointed relations on childTask (incoming=%v childOf=%v): %+v", hasIncoming, hasChildOf, childRels)
	}

	// Second and third runs must be 100% idempotent (zero duplicate tasks).
	tasksBefore, _ := st.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if err := migrateChecklistItems(ctx, st); err != nil {
		t.Fatalf("repeat migrateChecklistItems: %v", err)
	}
	if err := SeedDefaults(ctx, st); err != nil {
		t.Fatalf("repeat SeedDefaults: %v", err)
	}
	tasksAfter, _ := st.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if len(tasksAfter) != len(tasksBefore) {
		t.Fatalf("migration created duplicates: before=%d after=%d", len(tasksBefore), len(tasksAfter))
	}
}
