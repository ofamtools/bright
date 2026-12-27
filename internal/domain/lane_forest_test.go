package domain

import (
	"slices"
	"testing"
	"time"
)

func TestLaneForestPostOrder(t *testing.T) {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	mk := func(id, parent string, sec int) Record {
		props := map[string]any{"title": id}
		if parent != "" {
			props["parentId"] = parent
		}
		return Record{Kind: "lane", ID: id, Props: props, CreatedAt: base.Add(time.Duration(sec) * time.Second)}
	}
	forest := BuildLaneForest([]Record{
		mk("root", "", 1),
		mk("mid", "root", 2),
		mk("leaf-a", "mid", 3),
		mk("leaf-b", "mid", 4),
		mk("direct-leaf", "root", 5),
		mk("other", "", 6),
	})

	idsOf := func(recs []Record) []string {
		out := make([]string, len(recs))
		for i, r := range recs {
			out[i] = r.ID
		}
		return out
	}

	gotRoot := idsOf(forest.PostOrder("root"))
	wantRoot := []string{"leaf-a", "leaf-b", "mid", "direct-leaf", "root"}
	if !slices.Equal(gotRoot, wantRoot) {
		t.Fatalf("PostOrder(root) = %v, want %v", gotRoot, wantRoot)
	}

	gotMid := idsOf(forest.PostOrder("mid"))
	wantMid := []string{"leaf-a", "leaf-b", "mid"}
	if !slices.Equal(gotMid, wantMid) {
		t.Fatalf("PostOrder(mid) = %v, want %v", gotMid, wantMid)
	}

	gotLeaf := idsOf(forest.PostOrder("leaf-a"))
	if !slices.Equal(gotLeaf, []string{"leaf-a"}) {
		t.Fatalf("PostOrder(leaf-a) = %v, want [leaf-a]", gotLeaf)
	}
	if desc := idsOf(forest.Descendants("mid")); !slices.Equal(desc, []string{"leaf-a", "leaf-b"}) {
		t.Fatalf("Descendants(mid) = %v, want [leaf-a leaf-b]", desc)
	}
	if anc := idsOf(forest.Ancestors("leaf-a")); !slices.Equal(anc, []string{"mid", "root"}) {
		t.Fatalf("Ancestors(leaf-a) = %v, want [mid root]", anc)
	}
}
