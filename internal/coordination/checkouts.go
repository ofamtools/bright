package coordination

import (
	"cmp"
	"context"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

// Checkouts are all repos with their worktrees, the busiest repo first. It uses the same rules as
// the board, so an agent or a lane is on the same worktree in both.
func (r *Records) Checkouts(ctx context.Context) []domain.WorkRepo {
	lanes := r.lanesByWorktree()
	out := make([]domain.WorkRepo, 0, len(r.repos))
	at := map[string]int{}
	for _, rec := range r.repos {
		repo := domain.WorkRepo{ID: rec.ID, Name: rec.Title(), Path: rec.StringProp("path"), Branch: rec.StringProp("defaultBranch"), Release: r.Release(rec)}
		at[rec.ID] = len(out)
		out = append(out, repo)
	}
	for _, wt := range r.worktrees {
		if i, ok := at[wt.StringProp("repoId")]; ok {
			out[i].Trees = append(out[i].Trees, r.workTree(wt, out[i].Name, lanes[wt.ID]))
		}
	}
	for _, lane := range r.lanes {
		status := domain.LaneStatus(lane)
		if i, ok := at[r.places[lane.ID].repoID]; ok && domain.OpenLaneStatus(status) {
			out[i].Lanes = append(out[i].Lanes, domain.WorkLane{ID: lane.ID, Title: lane.Title(), Status: cmp.Or(status, "planned")})
			out[i].Tasks = append(out[i].Tasks, lane.StringProp("taskId"))
		}
	}
	for i := range out {
		repo := &out[i]
		for _, t := range repo.Trees {
			if !t.Removed && !t.Merged {
				repo.Tasks = append(repo.Tasks, t.TaskID)
			}
		}
		slices.Sort(repo.Tasks)
		repo.Tasks = slices.DeleteFunc(slices.Compact(repo.Tasks), func(id string) bool { return id == "" })
		slices.SortFunc(repo.Trees, func(a, b domain.WorkTree) int {
			return cmp.Or(first(a.Main, b.Main), first(!a.Removed, !b.Removed), b.Since.Compare(a.Since), cmp.Compare(a.ID, b.ID))
		})
	}
	slices.SortStableFunc(out, func(a, b domain.WorkRepo) int {
		return cmp.Or(cmp.Compare(len(b.Panes()), len(a.Panes())), cmp.Compare(len(b.Trees), len(a.Trees)), cmp.Compare(a.Name, b.Name))
	})
	countEdits(ctx, out)
	return out
}

// first orders what is true before what is not.
func first(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func (r *Records) workTree(wt domain.Record, repo string, lanes []domain.Record) domain.WorkTree {
	merged, _ := time.Parse(time.RFC3339, wt.StringProp("mergedAt"))
	t := domain.WorkTree{
		ID: wt.ID, RepoID: wt.StringProp("repoId"), Repo: repo, Branch: cmp.Or(wt.StringProp("branch"), "no branch"), Path: wt.StringProp("path"),
		Main: wt.BoolProp("mainCheckout"), Removed: !active(wt), Done: wt.BoolProp("workDone"), Merged: wt.BoolProp("merged"),
		MergedInto: wt.StringProp("mergedInto"), MergedAt: merged, Ahead: wt.IntProp("commitsAhead"),
		Behind: wt.IntProp("behind"), NotMovedOn: wt.StringProp("notMovedOn"),
		TaskID: wt.StringProp("taskId"), Since: wt.CreatedAt, ChangedAt: wt.UpdatedAt,
	}
	if wt.BoolProp("dirty") {
		t.Edits = domain.SomeEdits // until git says how many
	}
	for _, id := range r.panesIn(wt) {
		t.Panes = append(t.Panes, domain.WorkPane{ID: id, Name: r.paneName(id), Status: r.panes[id].StringProp("runStatus")})
	}
	for _, lane := range lanes {
		t.Lanes = append(t.Lanes, domain.WorkLane{ID: lane.ID, Title: lane.Title(), Status: cmp.Or(domain.LaneStatus(lane), "planned")})
		if !t.Main {
			t.TaskID = cmp.Or(t.TaskID, lane.StringProp("taskId"))
		}
	}
	if links := r.links[wt.ID].tasks; !t.Main && t.TaskID == "" && len(links) > 0 {
		t.TaskID = links[0]
	}
	return t
}

// lanesByWorktree are the lanes of each worktree, the oldest first. Cancelled lanes are left out.
func (r *Records) lanesByWorktree() map[string][]domain.Record {
	out := map[string][]domain.Record{}
	add := func(id string, lane domain.Record) {
		if !slices.ContainsFunc(out[id], func(have domain.Record) bool { return have.ID == lane.ID }) {
			out[id] = append(out[id], lane)
		}
	}
	byID := map[string]domain.Record{}
	for _, lane := range r.lanes {
		if domain.LaneStatus(lane) == "cancelled" {
			continue
		}
		byID[lane.ID] = lane
		if wt, ok := r.WorktreeOf(lane); ok {
			add(wt.ID, lane)
		}
	}
	for id, l := range r.links {
		for _, laneID := range l.lanes {
			if lane, ok := byID[laneID]; ok {
				add(id, lane)
			}
		}
	}
	for id := range out {
		slices.SortFunc(out[id], func(a, b domain.Record) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
		})
	}
	return out
}

// countEdits asks git how many files are not committed. Where git cannot say, the record counts.
func countEdits(ctx context.Context, repos []domain.WorkRepo) {
	var trees []*domain.WorkTree
	for i := range repos {
		for j := range repos[i].Trees {
			if t := &repos[i].Trees[j]; !t.Removed {
				trees = append(trees, t)
			}
		}
	}
	atOnce(len(trees), func(i int) {
		if n, err := gittrack.CountUncommitted(ctx, trees[i].Path); err == nil {
			trees[i].Edits = n
		}
	})
}
