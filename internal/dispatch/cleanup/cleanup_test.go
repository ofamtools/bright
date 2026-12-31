package cleanup

import (
	"cmp"
	"context"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st
}

func TestConsolidateTaskWhitespacePreservesParentsAndSingleUndo(t *testing.T) {
	ctx := store.ByUser(context.Background())
	st := openTestStore(t)

	mk := func(id, title, parentID string, order int) {
		t.Helper()
		props := map[string]any{"title": title, "order": order}
		if parentID != "" {
			props["parentId"] = parentID
		}
		if title == "" {
			props["spacer"] = true
		}
		if _, err := st.Create(ctx, "task", id, props); err != nil {
			t.Fatalf("create task %s: %v", id, err)
		}
	}

	mk("lead-1", "", "", 1)
	mk("lead-2", "", "", 2)
	mk("t-a", "Alpha", "", 3)
	mk("mid-1", "", "", 4)
	mk("mid-2", "", "", 5)
	mk("mid-3", "", "", 6)
	mk("t-b", "Beta", "", 7)
	mk("parent-blank", "", "", 8)
	mk("child-of-blank", "Kept child", "parent-blank", 1)
	mk("trail-1", "", "", 9)

	_, out, err := ConsolidateTaskWhitespace(ctx, st, map[string]any{})
	if err != nil {
		t.Fatalf("consolidate tasks: %v", err)
	}
	slices.Sort(out.ArchivedIDs)
	want := []string{"lead-1", "lead-2", "mid-2", "mid-3", "trail-1"}
	if !slices.Equal(out.ArchivedIDs, want) {
		t.Fatalf("archived = %v, want %v", out.ArchivedIDs, want)
	}

	// Spacer with child and single middle spacer MUST stay active.
	for _, kept := range []string{"mid-1", "parent-blank", "child-of-blank", "t-a", "t-b"} {
		rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: kept})
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("task %s should remain active: rec=%+v err=%v", kept, rec, err)
		}
	}

	// Single undo restores all 5 archived spacers.
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	for _, id := range want {
		rec, err := st.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil || rec.BoolProp("archived") {
			t.Fatalf("task %s should be restored after undo", id)
		}
	}
}

func TestConsolidateChecklistWhitespaceScopedAndUndo(t *testing.T) {
	ctx := store.ByUser(context.Background())
	st := openTestStore(t)

	if _, err := st.Create(ctx, "checklist", "cl-1", map[string]any{"title": "List 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "checklist", "cl-2", map[string]any{"title": "List 2"}); err != nil {
		t.Fatal(err)
	}
	mkItem := func(id, clID, title string, order int) {
		t.Helper()
		if _, err := st.Create(ctx, "checklist_item", id, map[string]any{"checklistId": clID, "title": title, "order": order}); err != nil {
			t.Fatal(err)
		}
	}
	mkItem("i-lead", "cl-1", "", 1)
	mkItem("i-a", "cl-1", "One", 2)
	mkItem("i-b1", "cl-1", "", 3)
	mkItem("i-b2", "cl-1", "", 4)
	mkItem("i-c", "cl-1", "Two", 5)
	mkItem("other-blank", "cl-2", "", 1)

	_, out, err := ConsolidateChecklistWhitespace(ctx, st, map[string]any{"checklistId": "cl-1"})
	if err != nil {
		t.Fatalf("consolidate checklist: %v", err)
	}
	slices.Sort(out.ArchivedIDs)
	if !slices.Equal(out.ArchivedIDs, []string{"i-b2", "i-lead"}) {
		t.Fatalf("archived = %v, want [i-b2 i-lead]", out.ArchivedIDs)
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "other-blank"}); err != nil || rec.BoolProp("archived") {
		t.Fatalf("cl-2 item must stay untouched when scoped to cl-1")
	}
	if _, err := st.Undo(ctx); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "i-lead"}); err != nil || rec.BoolProp("archived") {
		t.Fatalf("i-lead should be restored after undo")
	}
}

func TestConsolidateTaskWhitespaceFollowsTheOrderAndSectionsOfTheTasksPage(t *testing.T) {
	type row struct {
		id, title, parent, status string
		order                     int
	}
	doneBetween := []row{
		{id: "a", title: "A", order: 1}, {id: "s1", order: 2}, {id: "d", title: "D", status: "done", order: 3},
		{id: "s2", order: 4}, {id: "b", title: "B", order: 5},
	}
	for _, tc := range []struct {
		name string
		rows []row
		flat bool // ui.tasks_done_bottom is off
		want []string
	}{
		{name: "a task without an order comes last", rows: []row{
			{id: "a", title: "A", order: 1}, {id: "s", order: 2}, {id: "b", title: "B"},
		}},
		{name: "a done task between two spacers moves away", rows: doneBetween, want: []string{"s2"}},
		{name: "without a Done section it stays between them", rows: doneBetween, flat: true},
		{name: "a spacer right above the Done divider", rows: []row{
			{id: "a", title: "A", order: 1}, {id: "s", order: 2}, {id: "d", title: "D", status: "done", order: 3},
		}, want: []string{"s"}},
		{name: "a done task with open work below it is not in the Done section", rows: []row{
			{id: "a", title: "A", order: 1}, {id: "s", order: 2}, {id: "d", title: "D", status: "done", order: 3},
			{id: "k", title: "K", parent: "d", order: 1},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st := openTestStore(t)
			if tc.flat {
				if _, err := st.Upsert(ctx, "setting", "ui.tasks_done_bottom", map[string]any{"value": false}); err != nil {
					t.Fatal(err)
				}
			}
			for _, r := range tc.rows {
				props := map[string]any{"title": r.title, "spacer": r.title == "", "order": r.order, "parentId": r.parent, "status": cmp.Or(r.status, "todo")}
				if _, err := st.Create(ctx, "task", r.id, props); err != nil {
					t.Fatal(err)
				}
			}
			_, out, err := ConsolidateTaskWhitespace(ctx, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(out.ArchivedIDs, tc.want) {
				t.Fatalf("archived = %v, want %v", out.ArchivedIDs, tc.want)
			}
		})
	}
}
