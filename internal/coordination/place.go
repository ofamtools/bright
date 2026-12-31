package coordination

import (
	"context"
	"os"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

// place is the repo of a lane, and what told it when that was not a worktree.
type place struct{ repoID, by string }

// placeLanes finds the repo of every lane: from its worktree or pane, else from its parent or child
// lanes, else from its task, else from its project. Evidence that names several repos does not count.
func (r *Records) placeLanes(ctx context.Context) error {
	r.places = map[string]place{}
	for _, lane := range r.lanes {
		if at, ok := r.direct(lane); ok {
			r.places[lane.ID] = at
		}
	}
	r.spread()
	for _, lane := range r.unplaced() {
		if id := r.repoOfTask(ctx, lane.StringProp("taskId")); id != "" {
			r.places[lane.ID] = place{id, "its task"}
		}
	}
	r.spread()
	if rest := r.unplaced(); len(rest) > 0 {
		rels, err := r.store.RelationsOf(ctx, gittrack.EdgeInProject)
		if err != nil {
			return err
		}
		for _, lane := range rest {
			if id := r.repoOfProject(ctx, lane, rels); id != "" {
				r.places[lane.ID] = place{id, "its project"}
			}
		}
		r.spread()
	}
	for _, lane := range r.unplaced() {
		r.places[lane.ID] = place{repoID: domain.NoRepo}
	}
	return nil
}

// unplaced are the lanes without a repo that the board would show.
func (r *Records) unplaced() []domain.Record {
	var out []domain.Record
	for _, lane := range r.lanes {
		status := domain.LaneStatus(lane)
		if r.places[lane.ID].repoID == "" && status != "cancelled" && status != "parked" &&
			(domain.OpenLaneStatus(status) || r.now.Sub(lane.UpdatedAt) < doneFor) {
			out = append(out, lane)
		}
	}
	return out
}

// Homeless counts the open lanes that belong to no repo that Mabuchii knows.
func (r *Records) Homeless() int {
	n := 0
	for _, lane := range r.lanes {
		if r.places[lane.ID].repoID == domain.NoRepo && domain.OpenLaneStatus(domain.LaneStatus(lane)) {
			n++
		}
	}
	return n
}

func (r *Records) direct(lane domain.Record) (place, bool) {
	pane := r.panes[r.PaneOf(lane)]
	wt, ok := r.WorktreeOf(lane)
	if !ok {
		wt = r.worktrees[pane.StringProp("worktreeId")]
	}
	if repo, ok := r.Repo(wt.StringProp("repoId")); ok {
		return place{repoID: repo.ID}, true
	}
	if repo, _, ok := r.Find(pane.StringProp("cwd")); ok {
		return place{repo.ID, "the folder of its pane"}, true
	}
	return place{}, false
}

// spread gives lanes the repo of their parent, or else the one repo of their child lanes, until
// nothing changes.
func (r *Records) spread() {
	for changed := true; changed; {
		changed = false
		children := map[string][]string{} // repos of the child lanes
		for _, lane := range r.lanes {
			parent, at := lane.StringProp("parentId"), r.places[lane.ID]
			if at.repoID == "" {
				if up := r.places[parent].repoID; up != "" {
					at = place{up, "its parent lane"}
					r.places[lane.ID], changed = at, true
				}
			}
			if parent != "" && at.repoID != "" {
				children[parent] = append(children[parent], at.repoID)
			}
		}
		if changed {
			continue
		}
		for _, lane := range r.lanes {
			if r.places[lane.ID].repoID == "" {
				if id := only(children[lane.ID]); id != "" {
					r.places[lane.ID], changed = place{id, "its child lanes"}, true
				}
			}
		}
	}
}

// repoOfTask asks the worktrees and the folder of a task, and then of the tasks above it.
func (r *Records) repoOfTask(ctx context.Context, taskID string) string {
	seen := map[string]bool{}
	for taskID != "" && !seen[taskID] {
		seen[taskID] = true
		var ids []string
		for id, wt := range r.worktrees {
			if wt.StringProp("taskId") == taskID || slices.Contains(r.links[id].tasks, taskID) {
				if repo, ok := r.Repo(wt.StringProp("repoId")); ok {
					ids = append(ids, repo.ID)
				}
			}
		}
		if id := only(ids); id != "" {
			return id
		}
		task, err := r.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID})
		if err != nil {
			return ""
		}
		if repo, _, ok := r.Find(task.StringProp("cwd")); ok {
			return repo.ID
		}
		taskID = task.StringProp("parentId")
	}
	return ""
}

// repoOfProject asks the main folder of the lane's project, then all its folders and linked repos.
func (r *Records) repoOfProject(ctx context.Context, lane domain.Record, rels []domain.Relation) string {
	for _, project := range domain.ResolveProjects(lane, r.store.ProjectLookup(ctx)) {
		if id := only(r.reposAt(project.StringProp("cwd"))); id != "" {
			return id
		}
		var ids []string
		for _, dir := range domain.Strings(project.Props["dirs"]) {
			ids = append(ids, r.reposAt(dir)...)
		}
		for _, rel := range rels {
			if rel.From.Kind == "repo" && rel.To == project.Ref() {
				if repo, ok := r.Repo(rel.From.ID); ok {
					ids = append(ids, repo.ID)
				}
			}
		}
		if id := only(ids); id != "" {
			return id
		}
	}
	return ""
}

// reposAt is the repo that holds a folder, or else the repos in it. The home folder says nothing.
func (r *Records) reposAt(dir string) []string {
	if repo, _, ok := r.Find(dir); ok {
		return []string{repo.ID}
	}
	home, _ := os.UserHomeDir()
	dir = gittrack.Canonical(domain.ResolveCwd(dir))
	if dir == "" || dir == "/" || dir == gittrack.Canonical(home) {
		return nil
	}
	var ids []string
	for _, repo := range r.repos {
		if strings.HasPrefix(repo.StringProp("path"), dir+"/") {
			ids = append(ids, repo.ID)
		}
	}
	return ids
}

// only is the one ID that a list names, however often.
func only(ids []string) string {
	if len(ids) == 0 || slices.ContainsFunc(ids, func(id string) bool { return id != ids[0] }) {
		return ""
	}
	return ids[0]
}
