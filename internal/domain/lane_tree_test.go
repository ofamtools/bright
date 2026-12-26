package domain

import (
	"slices"
	"testing"
	"time"
)

func laneRec(id, parent, status string, sec int) Record {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	props := map[string]any{"title": id, "laneStatus": status}
	if parent != "" {
		props["parentId"] = parent
	}
	return Record{Kind: "lane", ID: id, Props: props, CreatedAt: base.Add(time.Duration(sec) * time.Second)}
}

func TestLaneTreePartialMergeNeverArchivesOrMutatesParent(t *testing.T) {
	forest := BuildLaneForest([]Record{
		laneRec("root", "", "running", 1),
		laneRec("sub-1", "root", "merged", 2),
		laneRec("sub-2", "root", "done", 3),
		laneRec("sub-3", "root", "running", 4),
	})

	tree, ok := forest.TreeFor("sub-2")
	if !ok || tree.Root().ID != "root" {
		t.Fatalf("TreeFor(sub-2) = (%q, %v), want root", tree.Root().ID, ok)
	}
	if LaneStateOf(tree.Root()).Merged() {
		t.Fatal("partial child merge must never mark parent merged")
	}
	if !tree.HasPartialMerge() || !tree.HasRunning() {
		t.Fatalf("expected HasPartialMerge=true HasRunning=true, got partial=%v running=%v", tree.HasPartialMerge(), tree.HasRunning())
	}
	if tree.TotalCount() != 3 || tree.WorkDoneCount() != 2 || tree.MergedCount() != 1 {
		t.Fatalf("counts = total:%d workDone:%d merged:%d, want 3/2/1", tree.TotalCount(), tree.WorkDoneCount(), tree.MergedCount())
	}
	if tree.AllWorkDone() || tree.AllMerged() || tree.Archivable(StrictMergedPolicy()) || tree.Archivable(LaneArchivePolicy{AllowCancelled: true}) {
		t.Fatal("partially merged tree must never be AllWorkDone, AllMerged, or Archivable")
	}

	blockers := tree.UnmergedNodes(StrictMergedPolicy())
	var blockerIDs []string
	for _, b := range blockers {
		blockerIDs = append(blockerIDs, b.ID)
	}
	if !slices.Equal(blockerIDs, []string{"root", "sub-2", "sub-3"}) {
		t.Fatalf("UnmergedNodes = %v, want [root sub-2 sub-3]", blockerIDs)
	}
}

func TestLaneTreeDoneOnlyNeverArchivable(t *testing.T) {
	forest := BuildLaneForest([]Record{
		laneRec("root", "", "done", 1),
		laneRec("sub-1", "root", "done", 2),
		laneRec("sub-2", "root", "done", 3),
	})
	tree, ok := forest.TreeFor("root")
	if !ok {
		t.Fatal("expected root tree")
	}
	if !tree.AllWorkDone() {
		t.Fatal("expected AllWorkDone=true for done-only tree")
	}
	if tree.AllMerged() || tree.HasPartialMerge() {
		t.Fatalf("done-only tree must have AllMerged=false, HasPartialMerge=false")
	}
	if tree.Archivable(StrictMergedPolicy()) || tree.Archivable(LaneArchivePolicy{AllowCancelled: true}) {
		t.Fatal("done-only tree must NEVER be Archivable")
	}
	if got := forest.ArchivableTrees(StrictMergedPolicy()); len(got) != 0 {
		t.Fatalf("expected 0 archivable trees for done-only forest, got %d", len(got))
	}
}

func TestLaneTreeFullMergeAndCancelledPolicy(t *testing.T) {
	forest := BuildLaneForest([]Record{
		// Tree 1: fully merged
		laneRec("m-root", "", "merged", 1),
		laneRec("m-sub", "m-root", "merged", 2),
		// Tree 2: merged + cancelled sublane
		laneRec("mc-root", "", "merged", 3),
		laneRec("mc-ok", "mc-root", "merged", 4),
		laneRec("mc-cancel", "mc-root", "cancelled", 5),
		// Tree 3: all cancelled (zero merged work -> never archivable even with AllowCancelled)
		laneRec("c-root", "", "cancelled", 6),
		laneRec("c-sub", "c-root", "cancelled", 7),
		// Tree 4: leaves merged, root still done -> NOT archivable!
		laneRec("r-done", "", "done", 8),
		laneRec("r-sub", "r-done", "merged", 9),
	})

	strict := forest.ArchivableTrees(StrictMergedPolicy())
	if len(strict) != 1 || strict[0].Root().ID != "m-root" {
		t.Fatalf("strict ArchivableTrees = %d, want only [m-root]", len(strict))
	}

	withCancel := forest.ArchivableTrees(LaneArchivePolicy{AllowCancelled: true})
	var ids []string
	for _, tr := range withCancel {
		ids = append(ids, tr.Root().ID)
	}
	if !slices.Equal(ids, []string{"m-root", "mc-root"}) {
		t.Fatalf("AllowCancelled ArchivableTrees = %v, want [m-root mc-root]", ids)
	}

	rDoneTree, _ := forest.TreeFor("r-done")
	if !rDoneTree.HasPartialMerge() || rDoneTree.Archivable(StrictMergedPolicy()) {
		t.Fatal("tree with merged child and done root must be partial merge and NOT archivable")
	}
}

func TestLaneTreeEffectiveRankAndSubtreeOf(t *testing.T) {
	forest := BuildLaneForest([]Record{
		laneRec("planned-with-running-kid", "", "planned", 1),
		laneRec("mid", "planned-with-running-kid", "planned", 2),
		laneRec("leaf-run", "mid", "running", 3),
		laneRec("leaf-done", "mid", "done", 4),
		laneRec("planned-with-review-kid", "", "planned", 5),
		laneRec("leaf-rev", "planned-with-review-kid", "review", 6),
		laneRec("just-planned", "", "planned", 7),
	})

	runTree, _ := forest.TreeFor("planned-with-running-kid")
	revTree, _ := forest.TreeFor("planned-with-review-kid")
	planTree, _ := forest.TreeFor("just-planned")

	if runTree.EffectiveRank() != 0 {
		t.Fatalf("planned root with running leaf EffectiveRank = %d, want 0", runTree.EffectiveRank())
	}
	if revTree.EffectiveRank() != 1 {
		t.Fatalf("planned root with review leaf EffectiveRank = %d, want 1", revTree.EffectiveRank())
	}
	if planTree.EffectiveRank() != 2 {
		t.Fatalf("just-planned EffectiveRank = %d, want 2", planTree.EffectiveRank())
	}
	if !(runTree.EffectiveRank() < revTree.EffectiveRank() && revTree.EffectiveRank() < planTree.EffectiveRank()) {
		t.Fatalf("expected running (%d) < review (%d) < planned (%d)", runTree.EffectiveRank(), revTree.EffectiveRank(), planTree.EffectiveRank())
	}

	// SubtreeOf works for intermediate nodes and leaves.
	midSub, ok := runTree.SubtreeOf("mid")
	if !ok || midSub.Root().ID != "mid" || midSub.TotalCount() != 2 || midSub.WorkDoneCount() != 1 || !midSub.HasRunning() {
		t.Fatalf("SubtreeOf(mid) unexpected: ok=%v total=%d done=%d running=%v", ok, midSub.TotalCount(), midSub.WorkDoneCount(), midSub.HasRunning())
	}
	if len(midSub.Descendants()) != 2 {
		t.Fatalf("midSub.Descendants() = %d, want 2", len(midSub.Descendants()))
	}
	if _, ok := runTree.SubtreeOf("missing"); ok {
		t.Fatal("SubtreeOf(missing) should return false")
	}
}
