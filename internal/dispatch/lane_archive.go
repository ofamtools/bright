package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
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
	laneID := laneToArchive(args)
	policy := domain.LaneArchivePolicy{AllowCancelled: domain.Truthy(args["includeCancelled"])}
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
		outcome, err := d.archiveLaneTrees(ctx, forest, []domain.LaneTree{tree}, 0, policy)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  archivedTreeText(rootTitle, outcome.ArchivedLanes),
			Done:     outcome,
		}, nil
	}

	ready := forest.ArchivableTrees(policy)
	doneUnmerged := 0
	for _, tr := range forest.Trees() {
		if !tr.Archivable(policy) && tr.AllWorkDone() {
			doneUnmerged++
		}
	}
	if len(ready) == 0 {
		msg := "No fully merged lane trees to archive"
		if doneUnmerged > 0 {
			msg = fmt.Sprintf("No fully merged lane trees to archive (%d done %s still unmerged)", doneUnmerged, pluralNoun(doneUnmerged, "tree", "trees"))
		}
		return Result{ActionID: actionID, Message: msg, Done: LaneArchiveOutcome{UnmergedDone: doneUnmerged, IncludeCancelled: policy.AllowCancelled}}, nil
	}
	outcome, err := d.archiveLaneTrees(ctx, forest, ready, doneUnmerged, policy)
	if err != nil {
		return Result{}, err
	}
	return Result{
		ActionID: actionID,
		Message:  archivedTreesText(len(ready), outcome.ArchivedLanes),
		Done:     outcome,
	}, nil
}

func (d *Dispatcher) archiveLaneTrees(ctx context.Context, forest domain.LaneForest, trees []domain.LaneTree, doneUnmerged int, policy domain.LaneArchivePolicy) (LaneArchiveOutcome, error) {
	var refs []domain.Ref
	rootTitles := make([]string, 0, len(trees))
	for _, tr := range trees {
		rootTitles = append(rootTitles, laneDisplayTitle(tr.Root()))
		for _, node := range forest.PostOrder(tr.Root().ID) {
			refs = append(refs, node.Ref())
		}
	}
	archived, err := d.store.ArchiveBatch(ctx, refs)
	if err != nil {
		return LaneArchiveOutcome{}, err
	}
	ids := make([]string, len(archived))
	for i, r := range archived {
		ids[i] = r.ID
	}
	return LaneArchiveOutcome{
		ArchivedTrees: len(trees), ArchivedLanes: len(archived), ArchivedRoots: rootTitles,
		ArchivedIDs: ids, UnmergedDone: doneUnmerged, IncludeCancelled: policy.AllowCancelled,
	}, nil
}

// laneToArchive is the lane that was named, or "" for all merged trees.
func laneToArchive(args map[string]any) string {
	return cmp.Or(strArg(args, "id"), strArg(args, "laneId"))
}

func archivedTreeText(title string, lanes int) string {
	return fmt.Sprintf("Archived merged lane tree %q (%d %s) — u to undo", title, lanes, pluralNoun(lanes, "lane", "lanes"))
}

func archivedTreesText(trees, lanes int) string {
	return fmt.Sprintf("Archived %d merged lane %s (%d %s) — u to undo", trees, pluralNoun(trees, "tree", "trees"), lanes, pluralNoun(lanes, "lane", "lanes"))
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
