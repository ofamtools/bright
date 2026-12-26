package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"bright/internal/domain"
)

// LaneArchiveOutcome is the structured result returned by lane.archive_finished.
type LaneArchiveOutcome struct {
	ArchivedTrees    int      `json:"archivedTrees"`
	ArchivedLanes    int      `json:"archivedLanes"`
	ArchivedRoots    []string `json:"archivedRoots,omitempty"`
	ArchivedIDs      []string `json:"archivedIds,omitempty"`
	UnmergedDone     int      `json:"unmergedDone,omitempty"`
	IncludeCancelled bool     `json:"includeCancelled,omitempty"`
}

func (d *Dispatcher) execLaneArchiveFinished(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	laneID := cmp.Or(strArg(args, "id"), strArg(args, "laneId"))
	includeCancelled := domain.Truthy(args["includeCancelled"])
	policy := domain.LaneArchivePolicy{AllowCancelled: includeCancelled}

	allLanes, err := d.store.List(ctx, domain.Query{Kind: "lane", Limit: 5000})
	if err != nil {
		return Result{}, err
	}
	activeLanes := make([]domain.Record, 0, len(allLanes))
	for _, l := range allLanes {
		if !l.BoolProp("archived") {
			activeLanes = append(activeLanes, l)
		}
	}
	forest := domain.BuildLaneForest(activeLanes)

	if laneID != "" {
		return d.archiveSingleMergedLaneTree(ctx, actionID, forest, laneID, policy)
	}
	return d.archiveAllMergedLaneTrees(ctx, actionID, forest, policy)
}

func (d *Dispatcher) archiveSingleMergedLaneTree(ctx context.Context, actionID string, forest domain.LaneForest, laneID string, policy domain.LaneArchivePolicy) (Result, error) {
	tree, ok := forest.TreeFor(laneID)
	if !ok {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "lane", ID: laneID}); err == nil && rec.BoolProp("archived") {
			return Result{}, fmt.Errorf("lane %q is already archived", laneDisplayTitle(rec))
		}
		return Result{}, fmt.Errorf("lane %q not found", laneID)
	}
	rootTitle := laneDisplayTitle(tree.Root())
	if !tree.Archivable(policy) {
		blockers := tree.UnmergedNodes(policy)
		if len(blockers) == 0 {
			return Result{}, fmt.Errorf("cannot archive %q: tree has no merged lanes", rootTitle)
		}
		return Result{}, fmt.Errorf("cannot archive %q: unmerged lane(s) remain (%s)", rootTitle, formatLaneBlockers(blockers, 4))
	}

	postOrder := forest.PostOrder(tree.Root().ID)
	refs := make([]domain.Ref, len(postOrder))
	for i, node := range postOrder {
		refs[i] = node.Ref()
	}
	archived, err := d.store.ArchiveBatch(ctx, refs)
	if err != nil {
		return Result{}, err
	}
	ids := make([]string, len(archived))
	for i, r := range archived {
		ids[i] = r.ID
	}
	outcome := LaneArchiveOutcome{
		ArchivedTrees:    1,
		ArchivedLanes:    len(archived),
		ArchivedRoots:    []string{rootTitle},
		ArchivedIDs:      ids,
		IncludeCancelled: policy.AllowCancelled,
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Archived merged lane tree %q (%d %s) — u to undo", rootTitle, len(archived), pluralNoun(len(archived), "lane", "lanes")),
		Done:     outcome,
	}, nil
}

func (d *Dispatcher) archiveAllMergedLaneTrees(ctx context.Context, actionID string, forest domain.LaneForest, policy domain.LaneArchivePolicy) (Result, error) {
	ready := forest.ArchivableTrees(policy)
	doneUnmerged := countDoneUnmergedTrees(forest, policy)
	if len(ready) == 0 {
		msg := "No fully merged lane trees to archive"
		if doneUnmerged > 0 {
			msg = fmt.Sprintf("No fully merged lane trees to archive (%d done %s still unmerged)", doneUnmerged, pluralNoun(doneUnmerged, "tree", "trees"))
		}
		return Result{
			ActionID: actionID,
			Message:  msg,
			Done: LaneArchiveOutcome{
				UnmergedDone:     doneUnmerged,
				IncludeCancelled: policy.AllowCancelled,
			},
		}, nil
	}

	var refs []domain.Ref
	rootTitles := make([]string, 0, len(ready))
	for _, tr := range ready {
		rootTitles = append(rootTitles, laneDisplayTitle(tr.Root()))
		for _, node := range forest.PostOrder(tr.Root().ID) {
			refs = append(refs, node.Ref())
		}
	}
	archived, err := d.store.ArchiveBatch(ctx, refs)
	if err != nil {
		return Result{}, err
	}
	ids := make([]string, len(archived))
	for i, r := range archived {
		ids[i] = r.ID
	}
	outcome := LaneArchiveOutcome{
		ArchivedTrees:    len(ready),
		ArchivedLanes:    len(archived),
		ArchivedRoots:    rootTitles,
		ArchivedIDs:      ids,
		UnmergedDone:     doneUnmerged,
		IncludeCancelled: policy.AllowCancelled,
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Archived %d merged lane %s (%d %s) — u to undo", len(ready), pluralNoun(len(ready), "tree", "trees"), len(archived), pluralNoun(len(archived), "lane", "lanes")),
		Done:     outcome,
	}, nil
}

func countDoneUnmergedTrees(forest domain.LaneForest, policy domain.LaneArchivePolicy) int {
	count := 0
	for _, tr := range forest.Trees() {
		if !tr.Archivable(policy) && tr.AllWorkDone() {
			count++
		}
	}
	return count
}

func laneDisplayTitle(r domain.Record) string {
	return cmp.Or(strings.TrimSpace(r.Title()), "Untitled lane")
}

func formatLaneBlockers(blockers []domain.Record, limit int) string {
	n := min(limit, len(blockers))
	parts := make([]string, 0, n)
	for _, b := range blockers[:n] {
		parts = append(parts, fmt.Sprintf("%s [%s]", laneDisplayTitle(b), domain.LaneStateOf(b).String()))
	}
	out := strings.Join(parts, ", ")
	if len(blockers) > limit {
		out += fmt.Sprintf(" (+%d more)", len(blockers)-limit)
	}
	return out
}

func pluralNoun(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}
