package gittrack

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Edges of the links. The task and project edges are the ones their pages already read.
const (
	EdgeUsesWorktree = "uses_worktree" // pane, lane or run to worktree
	EdgeUsesRepo     = "uses_repo"     // lane to repo
	EdgeHasArtifact  = "has_artifact"  // task to repo or worktree
	EdgeInProject    = "in_project"    // repo or worktree to project
)

// Touch says that a pane worked in a folder, or added a worktree.
type Touch struct {
	Pane string
	Task string   // from the pane's environment; the task on the pane record comes first
	Lane string   // MABUCHII_LANE_ID of the pane
	Run  string   // MABUCHII_RUN_ID of the pane
	Dir  string   // the folder it worked in
	Adds []string // names of worktrees it added
	Made bool     // git made Dir for the pane: it added the worktree, but does not work in it yet
}

// linker adds links between records. It only ever adds, and never a link the user removed.
type linker struct {
	store *store.Store
	rec   *Reconciler
	repo  domain.Record
	lanes []domain.Record
	added int
}

func (r *Reconciler) linker(ctx context.Context, repo domain.Record) *linker {
	lanes, _ := r.store.List(ctx, domain.Query{Kind: "lane", IncludeArchived: true})
	return &linker{store: r.store, rec: r, repo: repo, lanes: lanes}
}

func (l *linker) written() int { return l.added }

func (l *linker) link(ctx context.Context, from domain.Ref, edge string, to domain.Ref) bool {
	added := l.rec.link(ctx, from, edge, to)
	if added {
		l.added++
	}
	return added
}

// link adds one link and reports whether it is new.
func (r *Reconciler) link(ctx context.Context, from domain.Ref, edge string, to domain.Ref) bool {
	key := linkKey(from, edge, to)
	if _, known := r.settled[key]; known || from.ID == "" || to.ID == "" {
		return false
	}
	for _, ref := range []domain.Ref{from, to} {
		if _, err := r.store.Get(ctx, ref); err != nil {
			return false // a pane or task of another database
		}
	}
	rels, err := r.store.Related(ctx, to, edge)
	if err != nil {
		return false
	}
	exists := slices.ContainsFunc(rels, func(rel domain.Relation) bool { return rel.From == from && rel.To == to })
	if !exists {
		removed, err := r.store.WasUnlinked(ctx, from, to)
		if err != nil {
			return false
		}
		if !removed {
			if _, err := r.store.Relate(ctx, from, edge, to, map[string]any{"by": store.SetByMabuchii}); err != nil {
				return false
			}
			r.settled[key] = true
			return true
		}
	}
	r.settled[key] = exists
	return false
}

// linked reports whether link found or made the link.
func (r *Reconciler) linked(from domain.Ref, edge string, to domain.Ref) bool {
	return r.settled[linkKey(from, edge, to)]
}

func linkKey(from domain.Ref, edge string, to domain.Ref) string {
	return from.String() + " " + edge + " " + to.String()
}

// fill sets a single reference that is still empty, for the pages that read it.
func (l *linker) fill(ctx context.Context, ref domain.Ref, prop, value string) {
	if rec, err := l.store.Get(ctx, ref); err == nil && value != "" && rec.StringProp(prop) == "" {
		if _, err := l.store.SetProperty(ctx, ref, prop, value); err == nil {
			l.added++
		}
	}
}

// linkWorktree links what the records themselves say: the repo's projects, and lanes that name
// this worktree or its branch.
func (l *linker) linkWorktree(ctx context.Context, wt domain.Record) {
	l.linkWorktreeProjects(ctx, wt)
	for _, lane := range l.lanes {
		if l.namesWorktree(ctx, lane, wt) {
			l.linkLane(ctx, lane, wt)
		}
	}
}

func (l *linker) namesWorktree(ctx context.Context, lane, wt domain.Record) bool {
	if id := lane.StringProp("worktreeId"); id != "" {
		return id == wt.ID
	}
	branch := lane.StringProp("branch")
	if branch == "" || branch != wt.StringProp("branch") || branch == l.repo.StringProp("defaultBranch") {
		return false
	}
	// Two repos can have a branch of the same name. The lane's project then decides.
	twins, err := l.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"branch": branch}, IncludeArchived: true})
	if err != nil {
		return false
	}
	if !slices.ContainsFunc(twins, func(t domain.Record) bool { return t.StringProp("repoId") != l.repo.ID }) {
		return true
	}
	project := lane.StringProp("projectId")
	return project != "" && slices.Contains(l.rec.projectsOf(ctx, l.repo.Ref()), project)
}

func (l *linker) linkLane(ctx context.Context, lane, wt domain.Record) {
	added := l.link(ctx, lane.Ref(), EdgeUsesWorktree, wt.Ref())
	if !l.rec.linked(lane.Ref(), EdgeUsesWorktree, wt.Ref()) {
		return // the user took this lane off the worktree
	}
	l.link(ctx, lane.Ref(), EdgeUsesRepo, l.repo.Ref())
	if added && !wt.BoolProp("mainCheckout") {
		l.fill(ctx, lane.Ref(), "worktreeId", wt.ID)
		if wt.StringProp("branch") != l.repo.StringProp("defaultBranch") {
			l.fill(ctx, lane.Ref(), "branch", wt.StringProp("branch"))
		}
	}
	l.linkTask(ctx, lane.StringProp("taskId"), wt)
}

func (l *linker) linkTask(ctx context.Context, taskID string, wt domain.Record) {
	if taskID == "" {
		return
	}
	task := domain.Ref{Kind: "task", ID: taskID}
	l.link(ctx, task, EdgeHasArtifact, l.repo.Ref())
	if l.link(ctx, task, EdgeHasArtifact, wt.Ref()) && !wt.BoolProp("mainCheckout") {
		l.fill(ctx, wt.Ref(), "taskId", taskID)
	}
}

func (l *linker) applyTouch(ctx context.Context, t Touch, live []synced) {
	if i := indexOfDir(live, canonical(t.Dir)); i >= 0 {
		l.touchWorktree(ctx, t, live[i].rec, !t.Made)
	}
	for _, w := range live {
		if w.created && !w.at.main && slices.ContainsFunc(t.Adds, func(name string) bool { return filepath.Base(w.at.path) == name }) {
			l.touchWorktree(ctx, t, w.rec, false)
		}
	}
}

// indexOfDir finds the worktree that holds dir; the deepest one when they are nested.
func indexOfDir(live []synced, dir string) int {
	best := -1
	for i, w := range live {
		if within(dir, w.at.path) && (best < 0 || len(w.at.path) > len(live[best].at.path)) {
			best = i
		}
	}
	return best
}

// touchWorktree links a pane, with its current task and lane, to a worktree.
func (l *linker) touchWorktree(ctx context.Context, t Touch, wt domain.Record, worksThere bool) {
	pane, err := l.store.Get(ctx, domain.Ref{Kind: "pane", ID: t.Pane})
	if err != nil {
		return // a pane of another Mabuchii
	}
	l.link(ctx, pane.Ref(), EdgeUsesWorktree, wt.Ref())
	if worksThere {
		l.settlePaneWorktree(ctx, pane, wt)
	}
	l.linkTask(ctx, cmp.Or(pane.StringProp("taskId"), t.Task), wt)
	if t.Run != "" && !wt.BoolProp("mainCheckout") {
		run := domain.Ref{Kind: "run", ID: t.Run}
		if now, err := l.store.RunNow(ctx, t.Run); err == nil { // the pane has the ID from before a restart
			run = now.Ref()
		}
		if l.link(ctx, run, EdgeUsesWorktree, wt.Ref()) {
			l.fill(ctx, wt.Ref(), "runId", run.ID)
		}
	}
	if id := cmp.Or(t.Lane, l.onlyLane(ctx, pane)); id != "" {
		if lane, err := l.store.Get(ctx, domain.Ref{Kind: "lane", ID: id}); err == nil {
			l.linkLane(ctx, lane, wt)
		}
	}
}

// settlePaneWorktree keeps pane.worktreeId on the first worktree the pane works in. Being in the
// main checkout only counts until the pane works in a separate worktree.
func (l *linker) settlePaneWorktree(ctx context.Context, pane, wt domain.Record) {
	if id := pane.StringProp("worktreeId"); id != "" {
		cur, err := l.store.Get(ctx, domain.Ref{Kind: "worktree", ID: id})
		if err != nil || !cur.BoolProp("mainCheckout") || wt.BoolProp("mainCheckout") {
			return
		}
	}
	if unlinked, err := l.store.WasUnlinked(ctx, pane.Ref(), wt.Ref()); err != nil || unlinked {
		return
	}
	if _, err := l.store.SetProperty(ctx, pane.Ref(), "worktreeId", wt.ID); err == nil {
		l.added++
	}
}

// onlyLane is the pane's lane when it has claimed exactly one that is still open. A pane that
// orchestrates several lanes gets none: which of them the work is for would be a guess.
func (l *linker) onlyLane(ctx context.Context, pane domain.Record) string {
	claimed := map[string]bool{}
	for _, lane := range l.lanes {
		if lane.StringProp("paneId") == pane.ID || lane.StringProp("orchestratorPaneId") == pane.ID || lane.ID == pane.StringProp("laneId") {
			claimed[lane.ID] = domain.LaneStateOf(lane).Open()
		}
	}
	rels, _ := l.store.Related(ctx, pane.Ref(), "orchestrates")
	for _, rel := range rels {
		if _, seen := claimed[rel.To.ID]; !seen && rel.To.Kind == "lane" {
			claimed[rel.To.ID] = true
		}
	}
	only, open := "", ""
	opens := 0
	for id, isOpen := range claimed {
		only = id
		if isOpen {
			open = id
			opens++
		}
	}
	switch {
	case opens == 1:
		return open
	case len(claimed) == 1:
		return only
	}
	return ""
}

// lanesOf are the lanes linked to a worktree.
func (l *linker) lanesOf(ctx context.Context, wt domain.Record) []domain.Record {
	var out []domain.Record
	rels, _ := l.store.Related(ctx, wt.Ref(), "")
	seen := map[string]bool{}
	for _, rel := range rels {
		if rel.From.Kind != "lane" || seen[rel.From.ID] || rel.Edge != EdgeUsesWorktree && rel.Edge != "worktreeId" {
			continue
		}
		seen[rel.From.ID] = true
		if lane, err := l.store.Get(ctx, rel.From); err == nil {
			out = append(out, lane)
		}
	}
	return out
}

// settleWorkDone works out workDone: merged, or every linked lane is done or merged. Cancelled
// lanes do not count. A value set by hand stays.
func (l *linker) settleWorkDone(ctx context.Context, wt domain.Record, defaultBranch string) {
	wt, err := l.store.Get(ctx, wt.Ref())
	if err != nil || wt.StringProp("workDoneSetBy") == store.SetByHand {
		return
	}
	done := wt.BoolProp("merged")
	if branch := wt.StringProp("branch"); !done && !wt.BoolProp("mainCheckout") && branch != defaultBranch {
		finished, open := 0, 0
		for _, lane := range l.lanesOf(ctx, wt) {
			st := domain.LaneStateOf(lane)
			switch {
			case st.WorkDone():
				finished++
			case st.Cancelled():
			default:
				open++
			}
		}
		done = finished > 0 && open == 0
	}
	if _, wrote, err := writeChanges(ctx, l.store, wt.Ref(), wt, map[string]any{"workDone": done, "workDoneSetBy": store.SetByMabuchii}); err == nil && wrote {
		l.added++
	}
}

// markLanesMerged moves the lanes of a branch that was just merged on to merged.
func (l *linker) markLanesMerged(ctx context.Context, wt domain.Record) {
	branch := wt.StringProp("branch")
	for _, lane := range l.lanesOf(ctx, wt) {
		if branch == "" || lane.StringProp("branch") != branch {
			continue
		}
		switch domain.LaneStateOf(lane).String() {
		case "running", "review", "done":
			if _, err := l.store.SetProperty(ctx, lane.Ref(), "laneStatus", "merged"); err == nil {
				l.added++
			}
		}
	}
}

// LaneChanged links a lane to the worktrees it names and works out workDone again. It reads
// records only, not git.
func (r *Reconciler) LaneChanged(ctx context.Context, laneID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx = store.Automatic(ctx)
	lane, err := r.store.Get(ctx, domain.Ref{Kind: "lane", ID: laneID})
	if err != nil {
		return err
	}
	rels, err := r.store.Related(ctx, lane.Ref(), "")
	if err != nil {
		return err
	}
	ids := map[string]bool{lane.StringProp("worktreeId"): true}
	for _, rel := range rels {
		if rel.To.Kind == "worktree" {
			ids[rel.To.ID] = true
		}
	}
	if branch := strings.TrimSpace(lane.StringProp("branch")); branch != "" {
		same, err := r.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"branch": branch}})
		if err != nil {
			return err
		}
		for _, wt := range same {
			ids[wt.ID] = true
		}
	}
	for id := range ids {
		wt, err := r.store.Get(ctx, domain.Ref{Kind: "worktree", ID: id})
		if err != nil {
			continue
		}
		repo, err := r.store.Get(ctx, domain.Ref{Kind: "repo", ID: wt.StringProp("repoId")})
		if err != nil || repo.StringProp("trackedAt") == "" {
			continue
		}
		l := &linker{store: r.store, rec: r, repo: repo}
		if l.namesWorktree(ctx, lane, wt) {
			l.linkLane(ctx, lane, wt)
		}
		l.settleWorkDone(ctx, wt, repo.StringProp("defaultBranch"))
	}
	return nil
}
