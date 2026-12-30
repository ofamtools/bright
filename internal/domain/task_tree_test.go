package domain

import (
	"slices"
	"testing"
	"time"
)

func TestBuildTaskTreeWalksRootsToChildrenAndAppendsNewestAtBottom(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	mk := func(id, parent string, sec int) Record {
		return Record{
			Kind:      "task",
			ID:        id,
			CreatedAt: t0.Add(time.Duration(sec) * time.Second),
			Props:     map[string]any{"title": id, "parentId": parent},
		}
	}

	// Pass tasks in reverse/shuffled order plus an orphan whose parent doesn't exist.
	tasks := []Record{
		mk("child-2", "root-1", 4),
		mk("root-2", "", 5),
		mk("orphan", "missing-parent", 6),
		mk("child-1", "root-1", 2),
		mk("grand-1", "child-1", 3),
		mk("root-1", "", 1),
	}

	tree := BuildTaskTree(tasks, nil)
	got := make([]string, tree.Len())
	for i, r := range tree.Records() {
		got[i] = r.ID
	}
	want := []string{"root-1", "child-1", "grand-1", "child-2", "root-2", "orphan"}
	if !slices.Equal(got, want) {
		t.Fatalf("tree order = %v, want %v", got, want)
	}
	if tree.Depth("orphan") != 0 || tree.Parent("orphan") != "" {
		t.Fatalf("orphan should normalize to root depth 0, got depth=%d parent=%q", tree.Depth("orphan"), tree.Parent("orphan"))
	}
	if tree.Depth("grand-1") != 2 {
		t.Fatalf("grand-1 depth = %d, want 2", tree.Depth("grand-1"))
	}
	if above, ok := tree.Above("child-2"); !ok || above.ID != "grand-1" {
		t.Fatalf("Above(child-2) = (%q, %v), want grand-1", above.ID, ok)
	}
	if below, ok := tree.Below("child-2"); !ok || below.ID != "root-2" {
		t.Fatalf("Below(child-2) = (%q, %v), want root-2", below.ID, ok)
	}

	// Explicit container ranks reorder siblings while newly added unranked items append to bottom.
	cl := Record{Kind: "checklist", ID: "cl-1", Props: map[string]any{"itemOrder": []string{"root-2", "root-1"}}}
	ranked := BuildTaskTree(tasks, TaskOrderRanks([]Record{cl}))
	gotRanked := make([]string, ranked.Len())
	for i, r := range ranked.Records() {
		gotRanked[i] = r.ID
	}
	wantRanked := []string{"root-2", "root-1", "child-1", "grand-1", "child-2", "orphan"}
	if !slices.Equal(gotRanked, wantRanked) {
		t.Fatalf("ranked tree order = %v, want %v", gotRanked, wantRanked)
	}
}

func TestApplyTaskSiblingOrderUpdatesOnlyTargetParent(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	mk := func(id, parent string, sec int) Record {
		return Record{
			Kind:      "task",
			ID:        id,
			CreatedAt: t0.Add(time.Duration(sec) * time.Second),
			Props:     map[string]any{"title": id, "parentId": parent},
		}
	}
	r1 := mk("r1", "", 1)
	c1 := mk("c1", "r1", 2)
	c2 := mk("c2", "r1", 3)
	r2 := mk("r2", "", 4)
	all := []Record{r1, c1, c2, r2}

	next := ApplyTaskSiblingOrder(all, nil, "r1", []Record{c2, c1})
	want := []string{"r1", "c2", "c1", "r2"}
	if !slices.Equal(next, want) {
		t.Fatalf("ApplyTaskSiblingOrder = %v, want %v", next, want)
	}
}
