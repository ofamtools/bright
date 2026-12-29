package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

func TestArchiveCascadeIgnoresLinksToEarlierParents(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	d := New(st, catalog.NewDefault(), nil, nil)
	for id, parent := range map[string]string{"a": "", "kid": "a", "b": ""} {
		if _, err := st.Create(ctx, "task", id, map[string]any{"title": id, "status": "todo", "parentId": parent}); err != nil {
			t.Fatal(err)
		}
	}
	ref := func(id string) domain.Ref { return domain.Ref{Kind: "task", ID: id} }
	// b was a child of a once, and the link stayed behind.
	if _, err := st.Relate(ctx, ref("b"), "child_of", ref("a"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "record.delete", map[string]any{"kind": "task", "id": "a"}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"a": true, "kid": true, "b": false} {
		if rec, err := st.Get(ctx, ref(id)); err != nil || rec.BoolProp("archived") != want {
			t.Errorf("%s: archived = %v (%v), want %v", id, rec.BoolProp("archived"), err, want)
		}
	}
}

func TestTaskMoveReplacesParentLinksAndRefusesUnknownPosition(t *testing.T) {
	ctx := context.Background()
	st := openSummaryTestStore(t)
	d := New(st, catalog.NewDefault(), nil, nil)
	for id, parent := range map[string]string{"a": "", "old": "", "b": "a", "c": ""} {
		if _, err := st.Create(ctx, "task", id, map[string]any{"title": id, "status": "todo", "parentId": parent}); err != nil {
			t.Fatal(err)
		}
	}
	ref := func(id string) domain.Ref { return domain.Ref{Kind: "task", ID: id} }
	for _, link := range [][2]string{{"b", "a"}, {"b", "old"}, {"c", "b"}} {
		if _, err := st.Relate(ctx, ref(link[0]), "child_of", ref(link[1]), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Execute(ctx, "task.move", map[string]any{"id": "b", "position": "sideways"}); err == nil {
		t.Error("an unknown position was taken")
	}
	if rec, _ := st.Get(ctx, ref("b")); rec.StringProp("parentId") != "a" {
		t.Fatalf("the refused move changed the parent to %q", rec.StringProp("parentId"))
	}
	if _, err := d.Execute(ctx, "task.move", map[string]any{"id": "b", "parentId": "c"}); err != nil {
		t.Fatal(err)
	}
	rels, err := st.Related(ctx, ref("b"), "child_of")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rels {
		got[r.From.ID+">"+r.To.ID] = true
	}
	if len(got) != 2 || !got["b>c"] || !got["c>b"] { // c>b is a link of c, not of b
		t.Errorf("links = %v, want b>c and the untouched c>b", got)
	}
}
