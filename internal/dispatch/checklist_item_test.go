package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestChecklistItemCycleAndPickState(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)

	if _, err := st.Create(ctx, "checklist", "cl-ship", map[string]any{
		"title":  "Ship",
		"states": []string{"todo", "doing", "done"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "checklist_item", "ci-1", map[string]any{
		"title":       "Cut tag",
		"checklistId": "cl-ship",
		"state":       "todo",
	}); err != nil {
		t.Fatal(err)
	}

	// Cycle forward: todo -> doing -> done -> todo.
	for _, want := range []string{"doing", "done", "todo"} {
		if _, err := d.Execute(ctx, "checklist_item.cycle_state", map[string]any{"id": "ci-1"}); err != nil {
			t.Fatalf("cycle_state -> %s: %v", want, err)
		}
		rec, err := st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "ci-1"})
		if err != nil || rec.StringProp("state") != want {
			t.Fatalf("state = %q (err=%v), want %q", rec.StringProp("state"), err, want)
		}
	}

	// Cycle backward: todo -> done.
	if _, err := d.Execute(ctx, "checklist_item.cycle_state", map[string]any{"id": "ci-1", "delta": -1}); err != nil {
		t.Fatalf("cycle_state delta=-1: %v", err)
	}
	rec, _ := st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "ci-1"})
	if rec.StringProp("state") != "done" {
		t.Fatalf("after delta=-1 state = %q, want done", rec.StringProp("state"))
	}

	// Pick state directly via case-insensitive match.
	if _, err := d.Execute(ctx, "checklist_item.pick_state", map[string]any{"id": "ci-1", "state": "DOING"}); err != nil {
		t.Fatalf("pick_state: %v", err)
	}
	rec, _ = st.Get(ctx, domain.Ref{Kind: "checklist_item", ID: "ci-1"})
	if rec.StringProp("state") != "doing" {
		t.Fatalf("after pick_state state = %q, want doing", rec.StringProp("state"))
	}

	// Without state arg, pick_state returns UIEffect and owning checklist states.
	res, err := d.Execute(ctx, "checklist_item.pick_state", map[string]any{"id": "ci-1"})
	if err != nil || res.UIEffect != "checklist_item.pick_state" {
		t.Fatalf("pick_state without state = %+v err=%v", res, err)
	}
}
