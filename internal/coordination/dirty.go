package coordination

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

// Dirty is everything on the disk that is dirty or not pushed, in all worktrees
// that Mabuchii knows, and who works there. It reads git and conversations, and writes nothing.
func (r *Records) Dirty(ctx context.Context, where *Whereabouts) (domain.DirtyBoard, error) {
	start := time.Now()
	trees, err := r.dirtyTrees(ctx, where, func(string) bool { return true })
	if err != nil {
		return domain.DirtyBoard{}, err
	}
	board := domain.NewDirtyBoard(trees, r.now)
	board.Took = time.Since(start)
	return board, nil
}

// AtWork says of some worktrees who works there now, in a few words, by the same rules as Dirty.
// One without an answer is not surely left: Mabuchii cannot see everybody.
func (r *Records) AtWork(ctx context.Context, where *Whereabouts, worktrees ...string) (map[string]string, error) {
	if len(worktrees) == 0 {
		return nil, nil
	}
	trees, err := r.dirtyTrees(ctx, where, func(id string) bool { return slices.Contains(worktrees, id) })
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, t := range trees {
		if t.Busy() {
			out[t.WorktreeID] = t.AgentText(r.now)
		}
	}
	return out, nil
}

// DirtyIn is the same for one worktree.
func (r *Records) DirtyIn(ctx context.Context, where *Whereabouts, worktree string) (domain.DirtyTree, error) {
	trees, err := r.dirtyTrees(ctx, where, func(id string) bool { return id == worktree })
	if err != nil || len(trees) == 0 {
		return domain.DirtyTree{}, err
	}
	return trees[0], nil
}

// dirtyTrees reads the worktrees that are wanted.
func (r *Records) dirtyTrees(ctx context.Context, where *Whereabouts, want func(id string) bool) ([]domain.DirtyTree, error) {
	var recs []domain.Record
	paths := map[string]string{} // of all of them, as one can be inside another
	for _, wt := range r.worktrees {
		if active(wt) && wt.StringProp("path") != "" {
			paths[wt.ID] = wt.StringProp("path")
			if want(wt.ID) {
				recs = append(recs, wt)
			}
		}
	}
	lanes := r.lanesByWorktree()
	trees := make([]domain.DirtyTree, len(recs))
	read := make([]gittrack.Dirty, len(recs))
	atOnce(len(recs), func(i int) {
		trees[i], read[i] = r.dirtyTree(ctx, recs[i], lanes[recs[i].ID])
	})
	turns, err := r.store.List(ctx, domain.Query{Kind: "turn"})
	if err != nil {
		return nil, err
	}
	visits, seen := where.visits(conversations(turns), paths)
	work := r.turnTimes(turns, seen)
	for i := range trees {
		r.whoWasThere(&trees[i], read[i], recs[i], visits[recs[i].ID], work)
	}
	return trees, nil
}

func (r *Records) dirtyTree(ctx context.Context, wt domain.Record, lanes []domain.Record) (domain.DirtyTree, gittrack.Dirty) {
	repo, _ := r.Repo(wt.StringProp("repoId"))
	facts := r.workTree(wt, repo.Title(), lanes)
	t := domain.DirtyTree{
		WorktreeID: wt.ID, RepoID: facts.RepoID, Repo: facts.Repo, Branch: facts.Branch, Path: facts.Path,
		Main: facts.Main, Temporary: temporary(facts.Path), TaskID: facts.TaskID, Panes: facts.Panes, Lanes: facts.Lanes,
	}
	u, err := gittrack.ReadDirty(ctx, SourceOf(wt), repo.StringProp("defaultBranch"), t.Main)
	if err != nil {
		t.Problem = err.Error()
		return t, u
	}
	t.List, t.NoRemote = u.List(), u.NoRemote()
	t.Commits, t.CommitsN = u.Commits()
	if t.Main {
		if t.Stashes, err = gittrack.Stashes(ctx, t.Path); err != nil {
			t.List.LeftOut = append(t.List.LeftOut, "the stashes could not be read")
		}
	}
	return t, u
}

// SourceOf is where the dirty files of a worktree are read.
func SourceOf(wt domain.Record) domain.FileSource {
	return domain.FileSource{Kind: domain.FilesDirty, ID: wt.ID, Dir: wt.StringProp("path")}
}

// Worktree is a worktree record by ID.
func (r *Records) Worktree(id string) (domain.Record, bool) {
	wt, ok := r.worktrees[id]
	return wt, ok
}

func temporary(path string) bool {
	path = strings.TrimPrefix(path, "/private")
	for _, dir := range []string{"/tmp", "/var/tmp", "/var/folders", strings.TrimSuffix(os.TempDir(), "/")} {
		if strings.HasPrefix(path, dir+"/") {
			return true
		}
	}
	return false
}

// span is when an agent was at work on one turn. A running one has no end.
type span struct {
	start, end time.Time
	seen       bool // Mabuchii read what it did, so the turn alone says nothing more
}

func (s span) running() bool    { return s.end.IsZero() }
func (s span) since() time.Time { return s.start }
func (s span) until() time.Time { return s.end }
func (s span) read() bool       { return s.seen }

// has allows two seconds after the end: the end is known to the second only.
func (s span) has(at time.Time) bool {
	return !at.Before(s.start) && (s.running() || !at.After(s.end.Add(2*time.Second)))
}

// turnTimes are the turns of each pane as spans, the oldest first. seen are the conversations
// that were read.
func (r *Records) turnTimes(turns []domain.Record, seen map[string]bool) map[string][]span {
	byPane := map[string][]domain.Record{}
	for _, turn := range turns {
		if id := turn.StringProp("paneId"); id != "" {
			byPane[id] = append(byPane[id], turn)
		}
	}
	out := map[string][]span{}
	for id, list := range byPane {
		slices.SortFunc(list, func(a, b domain.Record) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
		})
		for i, turn := range list {
			var end time.Time
			last := i == len(list)-1
			if !last || !r.IsOpen(id) || !working(turn.StringProp("status")) {
				if end = lastReply(turn); end.IsZero() {
					// Nobody saw it end, so it ended at the latest when the next one began.
					if end = turn.UpdatedAt; !last && list[i+1].CreatedAt.Before(end) {
						end = list[i+1].CreatedAt
					}
				}
			}
			out[id] = append(out[id], span{start: turn.CreatedAt, end: end, seen: seen[turn.StringProp("transcriptPath")]})
		}
	}
	return out
}

func working(status string) bool { return status == "working" || status == "running" }

func lastReply(turn domain.Record) time.Time {
	times := domain.RecordStringSlice(turn.Props[domain.ReplyTimesProp])
	if len(times) == 0 {
		return time.Time{}
	}
	at, _ := time.Parse(time.RFC3339, times[len(times)-1])
	return at
}

// whoWasThere adds who is at work in a worktree, and who can have changed each file. Calls that
// were seen there come first. A pane that is only linked to the worktree counts by its turns, and
// only while Mabuchii cannot read what it did in them.
func (r *Records) whoWasThere(t *domain.DirtyTree, u gittrack.Dirty, wt domain.Record, visits []visit, work map[string][]span) {
	r.atWork(t, visits)
	linked := r.linkedPanes(wt.ID)
	for _, id := range linked {
		spans := work[id]
		if len(spans) == 0 || spans[len(spans)-1].read() {
			continue
		}
		s := spans[len(spans)-1]
		if !s.running() {
			t.LastWork = later(t.LastWork, s.until())
		} else if slices.ContainsFunc(t.Panes, func(p domain.WorkPane) bool { return p.ID == id }) {
			r.addAtWork(t, id, "", s.since())
		}
	}
	for i := range t.List.Files {
		f := &t.List.Files[i]
		f.By = r.changedBy(filepath.Join(gittrack.Canonical(t.Path), f.Path), f.ChangedAt, visits, linked, work, u)
		if age := r.now.Sub(f.ChangedAt); f.By.Sureness == domain.WhoUnknown && age < StillThere && age > -time.Minute {
			t.Somebody = later(t.Somebody, f.ChangedAt)
		}
	}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// linkedPanes is every pane that ever used the worktree, as far as the records say.
func (r *Records) linkedPanes(worktree string) []string {
	var out []string
	for id, pane := range r.panes {
		if pane.StringProp("worktreeId") == worktree {
			out = append(out, id)
		}
	}
	for _, id := range r.links[worktree].panes {
		if _, known := r.panes[id]; known && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// atWork finds the agents whose calls were in the worktree up to now. One is there since its
// first call without a long break after it.
func (r *Records) atWork(t *domain.DirtyTree, visits []visit) {
	type stay struct{ since, until time.Time }
	stays := map[domain.WorkPane]stay{}
	var order []domain.WorkPane
	for _, v := range visits {
		who := v.who()
		s, met := stays[who]
		if !met {
			order = append(order, who)
		}
		if v.since().Sub(s.until) > StillThere {
			s.since = v.since()
		}
		s.until = later(s.until, v.until())
		stays[who] = s
	}
	for _, who := range order {
		s := stays[who]
		if r.IsOpen(who.ID) && r.now.Sub(s.until) < StillThere {
			r.addAtWork(t, who.ID, who.Helper, s.since)
		} else {
			t.LastWork = later(t.LastWork, s.until)
		}
	}
}

func (r *Records) addAtWork(t *domain.DirtyTree, pane, helper string, since time.Time) {
	t.AtWork = append(t.AtWork, r.workPane(pane, helper))
	if t.WorkSince.IsZero() || since.Before(t.WorkSince) {
		t.WorkSince = since
	}
}

func (r *Records) workPane(id, helper string) domain.WorkPane {
	return domain.WorkPane{ID: id, Name: r.paneName(id), Helper: helper, Status: r.panes[id].StringProp("runStatus")}
}

// changedBy compares the time of the file with the calls of agents. That is never sure: the edit
// tool can have written one line, and somebody else the others.
func (r *Records) changedBy(path string, at time.Time, visits []visit, linked []string, work map[string][]span, u gittrack.Dirty) domain.ChangedBy {
	unknown := func(why string) domain.ChangedBy { return domain.ChangedBy{Sureness: domain.WhoUnknown, Why: why} }
	if at.IsZero() {
		return unknown("the file is gone, and so is the time of its last change")
	}
	when := at.Local().Format("15:04")
	if r.now.Sub(at) > 20*time.Hour {
		when = at.Local().Format("2 Jan 15:04")
	}
	var wrote, there []domain.WorkPane
	add := func(to []domain.WorkPane, who domain.WorkPane) []domain.WorkPane {
		if who = r.workPane(who.ID, who.Helper); !slices.Contains(to, who) {
			to = append(to, who)
		}
		return to
	}
	for _, v := range visits {
		if v.has(at) {
			there = add(there, v.who())
			if v.wrote(path) {
				wrote = add(wrote, v.who())
			}
		}
	}
	if len(wrote) == 1 {
		return domain.ChangedBy{Sureness: domain.WhoLikely, Panes: wrote, Why: "its edit tool wrote this file at " + when}
	}
	if u.GitWrote(at) {
		return unknown("a git command moved this worktree in the same second")
	}
	for _, id := range linked {
		if slices.ContainsFunc(work[id], func(s span) bool { return !s.read() && s.has(at) }) {
			there = add(there, domain.WorkPane{ID: id})
		}
	}
	by := domain.ChangedBy{Sureness: domain.WhoSeveral, Panes: there}
	switch len(there) {
	case 0:
		return unknown("no agent that Mabuchii knows of was at work here at " + when)
	case 1:
		by.Sureness, by.Why = domain.WhoLikely, "the only one at work here at "+when
	case 2:
		by.Why = "both were at work here at " + when
	default:
		by.Why = fmt.Sprintf("all %d were at work here at %s", len(there), when)
	}
	return by
}
