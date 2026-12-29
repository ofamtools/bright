// Package coordination reads who works on what in a repo. It keeps nothing of its own: lanes,
// panes, worktrees and repos are records, and git says which files are changed.
package coordination

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/stagelog"
	"ofam.dev/mabuchii/internal/store"
)

const (
	doneFor   = 24 * time.Hour // how long finished work stays on the board
	gitAtOnce = 8
)

// PaneOpen tells whether a pane is running. known is false when nobody can say.
type PaneOpen func(paneID string) (open, known bool)

// Records is one look at the lanes, panes, worktrees and repos.
type Records struct {
	store     *store.Store
	now       time.Time
	paneOpen  PaneOpen
	repos     []domain.Record
	lanes     []domain.Record
	panes     map[string]domain.Record
	worktrees map[string]domain.Record
	links     map[string]links // by worktree
	places    map[string]place // by lane
	stages    *stagelog.Index
}

// links are the records that say they use a worktree.
type links struct{ lanes, panes, tasks []string }

// Load reads the records. paneOpen may be nil: then the pane records say what is running.
func Load(ctx context.Context, st *store.Store, paneOpen PaneOpen) (*Records, error) {
	r := &Records{store: st, now: time.Now(), paneOpen: paneOpen, panes: map[string]domain.Record{}, worktrees: map[string]domain.Record{}, links: map[string]links{}}
	var err error
	if r.repos, err = st.List(ctx, domain.Query{Kind: "repo"}); err != nil {
		return nil, err
	}
	if r.lanes, err = st.List(ctx, domain.Query{Kind: "lane"}); err != nil {
		return nil, err
	}
	for kind, into := range map[string]map[string]domain.Record{"pane": r.panes, "worktree": r.worktrees} {
		recs, err := st.List(ctx, domain.Query{Kind: kind, IncludeArchived: kind == "pane"})
		if err != nil {
			return nil, err
		}
		for _, rec := range recs {
			into[rec.ID] = rec
		}
	}
	rels, err := st.RelationsOf(ctx, gittrack.EdgeUsesWorktree)
	if err != nil {
		return nil, err
	}
	for _, rel := range rels {
		l := r.links[rel.To.ID]
		switch rel.From.Kind {
		case "lane":
			l.lanes = append(l.lanes, rel.From.ID)
		case "pane":
			l.panes = append(l.panes, rel.From.ID)
		case "task":
			l.tasks = append(l.tasks, rel.From.ID)
		}
		r.links[rel.To.ID] = l
	}
	if r.stages, err = stagelog.LoadIndex(ctx, st); err != nil {
		return nil, err
	}
	return r, r.placeLanes(ctx)
}

// IsOpen reports whether a pane is running.
func (r *Records) IsOpen(paneID string) bool {
	if paneID == "" {
		return false
	}
	if r.paneOpen != nil {
		if open, known := r.paneOpen(paneID); known {
			return open
		}
	}
	pane, ok := r.panes[paneID]
	return ok && RecordOpen(pane)
}

// RecordOpen is what a pane record itself says about running.
func RecordOpen(pane domain.Record) bool {
	switch pane.StringProp("runStatus") {
	case "", "exited", "archived":
		return false
	}
	return !pane.BoolProp("archived")
}

// Find is the tracked repo and worktree that a folder is in.
func (r *Records) Find(dir string) (repo, worktree domain.Record, ok bool) {
	dir = gittrack.Canonical(domain.ResolveCwd(dir))
	if dir == "" {
		return repo, worktree, false
	}
	inside := func(path string) bool {
		return path != "" && (dir == path || strings.HasPrefix(dir, strings.TrimSuffix(path, "/")+"/"))
	}
	for _, wt := range r.worktrees {
		if path := wt.StringProp("path"); active(wt) && inside(path) && len(path) > len(worktree.StringProp("path")) {
			worktree = wt
		}
	}
	best := ""
	for _, rec := range r.repos {
		path := rec.StringProp("path")
		if rec.ID == worktree.StringProp("repoId") || worktree.ID == "" && inside(path) && len(path) > len(best) {
			repo, best = rec, path
		}
	}
	return repo, worktree, repo.ID != ""
}

// Repo is a repo record by ID.
func (r *Records) Repo(id string) (domain.Record, bool) {
	i := slices.IndexFunc(r.repos, func(rec domain.Record) bool { return rec.ID == id })
	if i < 0 {
		return domain.Record{}, false
	}
	return r.repos[i], true
}

// Lanes are all lanes that are not archived.
func (r *Records) Lanes() []domain.Record { return r.lanes }

func active(wt domain.Record) bool {
	return wt.StringProp("status") != "removed" && !wt.BoolProp("archived")
}

// Busy lists a board without changed files for every repo that has work, the busiest first. Lanes
// of no known repo are on a board of their own at the end.
func (r *Records) Busy() []domain.WorkBoard {
	var out []domain.WorkBoard
	for _, repo := range r.repos {
		if b := r.outline(repo, false); len(b.Items) > 0 || b.Release.Held() {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(a, b domain.WorkBoard) int {
		return cmp.Or(cmp.Compare(len(b.Group(domain.WorkNow)), len(a.Group(domain.WorkNow))), cmp.Compare(a.Repo, b.Repo))
	})
	loose := domain.Record{Kind: "repo", ID: domain.NoRepo, Props: map[string]any{"title": "No repo"}}
	if b := r.outline(loose, false); len(b.Items) > 0 {
		out = append(out, b)
	}
	return out
}

// Board is the whole board of a repo, with the files that git says are changed.
func (r *Records) Board(ctx context.Context, repo domain.Record) domain.WorkBoard {
	b := r.outline(repo, true)
	changed := r.changedFiles(ctx, repo, b.Items)
	b.Items = slices.DeleteFunc(b.Items, func(it domain.WorkItem) bool {
		return it.LaneID == "" && it.StageLogID == "" && len(changed[it.WorktreeID]) == 0
	})
	for i := range b.Items {
		if it := &b.Items[i]; it.Group != domain.WorkDone {
			it.Changed = changed[it.WorktreeID]
			it.ChangedN = len(it.Changed)
		}
	}
	domain.MarkOverlaps(b.Items)
	return b
}

// outline is the board as far as the records tell it. With all it also has the worktrees without a
// lane that look unchanged, for git to say.
func (r *Records) outline(repo domain.Record, all bool) domain.WorkBoard {
	b := domain.WorkBoard{RepoID: repo.ID, Repo: repo.Title(), Path: repo.StringProp("path"), Release: r.Release(repo), ReadAt: r.now}
	taken := map[string]bool{} // worktrees and panes that an open lane is about
	for _, lane := range r.lanes {
		it, ok := r.laneItem(repo, lane, b.Release)
		if !ok {
			continue
		}
		b.Items = append(b.Items, it)
	}
	for _, lane := range r.lanes {
		if !domain.OpenLaneStatus(domain.LaneStatus(lane)) {
			continue
		}
		wt, ok := r.WorktreeOf(lane)
		if ok {
			taken["worktree:"+wt.ID] = true
		} else {
			taken["pane:"+lane.StringProp("paneId")] = true
		}
		for id, l := range r.links {
			if slices.Contains(l.lanes, lane.ID) {
				taken["worktree:"+id] = true
			}
		}
	}
	for _, wt := range r.worktrees {
		if wt.StringProp("repoId") != repo.ID || !active(wt) || wt.BoolProp("workDone") || taken["worktree:"+wt.ID] ||
			!all && !wt.BoolProp("dirty") && wt.IntProp("commitsAhead") == 0 {
			continue
		}
		if pane := r.paneIn(wt); pane != "" && !taken["pane:"+pane] {
			b.Items = append(b.Items, domain.WorkItem{
				Group: domain.WorkNow, PaneID: pane, Pane: r.paneName(pane), PaneOpen: true, Releasing: pane == b.Release.PaneID,
				TaskID: cmp.Or(wt.StringProp("taskId"), r.panes[pane].StringProp("taskId")), WorktreeID: wt.ID, Path: wt.StringProp("path"), Branch: wt.StringProp("branch"), UpdatedAt: wt.UpdatedAt,
			})
		}
	}
	created := map[string]time.Time{}
	for _, lane := range r.lanes {
		created[lane.ID] = lane.CreatedAt
	}
	slices.SortStableFunc(b.Items, func(x, y domain.WorkItem) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), created[y.LaneID].Compare(created[x.LaneID]), cmp.Compare(x.LaneID+x.WorktreeID, y.LaneID+y.WorktreeID))
	})
	if r.stages != nil {
		b.Items = r.stages.ApplyToBoard(b.Items, stagelog.BoardContext{
			Repo: repo, Repos: r.repos, Panes: r.panes, Worktrees: r.worktrees, Lanes: r.lanes,
			LaneRepo: func(id string) string { return r.places[id].repoID }, PaneOpen: r.IsOpen, PaneName: r.paneName,
		})
	}
	b.Items = r.tree(b.Items, created)
	return b
}

// rank orders the lines: process stages, working now, open issues, planned, open without an agent, done.
func rank(it domain.WorkItem) int {
	group := 0
	if !it.Group.IsStage() {
		group = 1 + slices.Index([]domain.WorkGroup{domain.WorkNow, domain.WorkIssues, domain.WorkPlanned, domain.WorkNobody, domain.WorkDone}, it.Group)
	}
	status := slices.Index([]string{"running", "blocked", "failed", "review"}, it.Status)
	if status < 0 {
		status = 9
	}
	return group*10 + status
}

// Release is the release turn on a repo record.
func (r *Records) Release(repo domain.Record) domain.ReleaseTurn {
	pane := repo.StringProp(domain.ReleasePaneProp)
	if pane == "" {
		return domain.ReleaseTurn{}
	}
	since, _ := time.Parse(time.RFC3339, repo.StringProp(domain.ReleaseSinceProp))
	return domain.ReleaseTurn{PaneID: pane, Pane: r.paneName(pane), PaneOpen: r.IsOpen(pane), Since: since, Version: repo.StringProp(domain.ReleaseVersionProp)}
}

func (r *Records) paneName(id string) string {
	if pane, ok := r.panes[id]; ok {
		return pane.Title()
	}
	return id
}

// laneItem is the line of a lane, when the lane is about this repo.
func (r *Records) laneItem(repo, lane domain.Record, turn domain.ReleaseTurn) (domain.WorkItem, bool) {
	at := r.places[lane.ID]
	if at.repoID != repo.ID {
		return domain.WorkItem{}, false
	}
	pane := r.PaneOf(lane)
	wt, _ := r.WorktreeOf(lane)
	it := domain.WorkItem{
		LaneID: lane.ID, RepoBy: at.by, ParentID: lane.StringProp("parentId"), Title: lane.Title(), Status: domain.LaneStatus(lane), Note: strings.TrimSpace(lane.StringProp("summary")), WaitingFor: strings.TrimSpace(lane.StringProp("waitingFor")),
		PaneID: pane, Pane: r.paneName(pane), PaneOpen: r.IsOpen(pane),
		TaskID: lane.StringProp("taskId"), WorktreeID: wt.ID, Path: wt.StringProp("path"), Branch: cmp.Or(wt.StringProp("branch"), lane.StringProp("branch")),
		Declared: domain.ParsePaths(lane.StringProp("files"), cmp.Or(wt.StringProp("path"), repo.StringProp("path"))), UpdatedAt: lane.UpdatedAt,
	}
	switch {
	case it.Status == "cancelled" || it.Status == "parked":
		return it, false
	case !domain.OpenLaneStatus(it.Status):
		it.Group = domain.WorkDone
		return it, r.now.Sub(lane.UpdatedAt) < doneFor
	case it.Status == "planned" || it.Status == "":
		it.Group = domain.WorkPlanned
	case it.PaneOpen:
		it.Group = domain.WorkNow
		it.Releasing = pane == turn.PaneID
	default:
		it.Group = domain.WorkNobody
	}
	return it, true
}

// PaneOf is the pane that works on a lane: its own, or else the one that runs it with subagents.
func (r *Records) PaneOf(lane domain.Record) string {
	return cmp.Or(lane.StringProp("paneId"), lane.StringProp("orchestratorPaneId"))
}

// WorktreeOf is the worktree of a lane, or else the one that its pane works in.
func (r *Records) WorktreeOf(lane domain.Record) (domain.Record, bool) {
	if wt, ok := r.LinkedWorktree(lane); ok {
		return wt, true
	}
	// A pane that only runs the lane with subagents works somewhere else, so it does not count.
	wt, ok := r.worktrees[r.panes[lane.StringProp("paneId")].StringProp("worktreeId")]
	return wt, ok
}

// LinkedWorktree is the worktree that a lane names, or one that is linked to it.
func (r *Records) LinkedWorktree(lane domain.Record) (domain.Record, bool) {
	if wt, ok := r.worktrees[lane.StringProp("worktreeId")]; ok {
		return wt, true
	}
	mine := r.panes[r.PaneOf(lane)].StringProp("worktreeId")
	var best domain.Record
	for id, l := range r.links {
		wt, ok := r.worktrees[id]
		if !ok || !slices.Contains(l.lanes, lane.ID) {
			continue
		}
		if id == mine {
			return wt, true
		}
		if best.ID == "" || active(wt) && !active(best) || active(wt) == active(best) && wt.CreatedAt.After(best.CreatedAt) {
			best = wt
		}
	}
	return best, best.ID != ""
}

// paneIn is an open pane that works in a worktree. Many panes pass through the main checkout, so
// there only a pane that has no other worktree counts.
func (r *Records) paneIn(wt domain.Record) string {
	if all := r.panesIn(wt); len(all) > 0 {
		return all[0]
	}
	return ""
}

func (r *Records) panesIn(wt domain.Record) []string {
	var in, passed []string
	for id, pane := range r.panes {
		if pane.StringProp("worktreeId") == wt.ID && r.IsOpen(id) {
			in = append(in, id)
		}
	}
	if !wt.BoolProp("mainCheckout") {
		for _, id := range r.links[wt.ID].panes {
			if r.IsOpen(id) && !slices.Contains(in, id) {
				passed = append(passed, id)
			}
		}
	}
	slices.Sort(in)
	slices.Sort(passed)
	return append(in, passed...)
}

// changedFiles asks git about every worktree on the board, several at a time. A worktree that
// git cannot read counts as unchanged.
func (r *Records) changedFiles(ctx context.Context, repo domain.Record, items []domain.WorkItem) map[string][]string {
	var ids []string
	for _, it := range items {
		if it.Group != domain.WorkDone && active(r.worktrees[it.WorktreeID]) && it.WorktreeID != "" && !slices.Contains(ids, it.WorktreeID) {
			ids = append(ids, it.WorktreeID)
		}
	}
	files := make([][]string, len(ids))
	atOnce(len(ids), func(i int) {
		wt := r.worktrees[ids[i]]
		files[i], _ = gittrack.ChangedFiles(ctx, wt.StringProp("path"), repo.StringProp("defaultBranch"), wt.BoolProp("merged"))
	})
	out := map[string][]string{}
	for i, id := range ids {
		out[id] = files[i]
	}
	return out
}

// atOnce does something n times, several at a time, and waits for all of it.
func atOnce(n int, do func(i int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, gitAtOnce)
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			do(i)
		})
	}
	wg.Wait()
}
