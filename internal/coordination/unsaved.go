package coordination

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/gittrack"
)

// Unsaved is everything on the disk that is in no commit, or only on this Mac, in all worktrees
// that Bright knows. It reads git and writes nothing.
func (r *Records) Unsaved(ctx context.Context) (domain.UnsavedBoard, error) {
	start := time.Now()
	var recs []domain.Record
	for _, wt := range r.worktrees {
		if active(wt) && wt.StringProp("path") != "" {
			recs = append(recs, wt)
		}
	}
	lanes := r.lanesByWorktree()
	trees := make([]domain.UnsavedTree, len(recs))
	read := make([]gittrack.Unsaved, len(recs))
	atOnce(len(recs), func(i int) {
		trees[i], read[i] = r.unsavedTree(ctx, recs[i], lanes[recs[i].ID])
	})
	work, err := r.turnTimes(ctx)
	if err != nil {
		return domain.UnsavedBoard{}, err
	}
	for i := range trees {
		r.whoWasThere(&trees[i], read[i], recs[i], work)
	}
	board := domain.NewUnsavedBoard(trees, r.now)
	board.Took = time.Since(start)
	return board, nil
}

func (r *Records) unsavedTree(ctx context.Context, wt domain.Record, lanes []domain.Record) (domain.UnsavedTree, gittrack.Unsaved) {
	repo, _ := r.Repo(wt.StringProp("repoId"))
	facts := r.workTree(wt, repo.Title(), lanes)
	t := domain.UnsavedTree{
		WorktreeID: wt.ID, RepoID: facts.RepoID, Repo: facts.Repo, Branch: facts.Branch, Path: facts.Path,
		Main: facts.Main, Temporary: temporary(facts.Path), TaskID: facts.TaskID, Panes: facts.Panes, Lanes: facts.Lanes,
	}
	u, err := gittrack.ReadUnsaved(ctx, SourceOf(wt), repo.StringProp("defaultBranch"), t.Main)
	if err != nil {
		t.Problem = err.Error()
		return t, u
	}
	t.List, t.NoRemote = u.List(), u.NoRemote()
	t.Commits, t.CommitsN = u.Commits()
	if t.Main {
		if t.Aside, err = gittrack.SetAside(ctx, t.Path); err != nil {
			t.List.LeftOut = append(t.List.LeftOut, "what is set aside (git: stash) could not be read")
		}
	}
	return t, u
}

// SourceOf is where the unsaved files of a worktree are read.
func SourceOf(wt domain.Record) domain.FileSource {
	return domain.FileSource{Kind: domain.FilesUnsaved, ID: wt.ID, Dir: wt.StringProp("path")}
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
type span struct{ start, end time.Time }

func (s span) running() bool    { return s.end.IsZero() }
func (s span) since() time.Time { return s.start }
func (s span) until() time.Time { return s.end }

// has allows two seconds after the end: the end is known to the second only.
func (s span) has(at time.Time) bool {
	return !at.Before(s.start) && (s.running() || !at.After(s.end.Add(2*time.Second)))
}

// turnTimes are the turns of each pane as spans, the oldest first.
func (r *Records) turnTimes(ctx context.Context) (map[string][]span, error) {
	turns, err := r.store.List(ctx, domain.Query{Kind: "turn"})
	if err != nil {
		return nil, err
	}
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
			out[id] = append(out[id], span{start: turn.CreatedAt, end: end})
		}
	}
	return out, nil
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

// whoWasThere adds who is at work in a worktree, and who can have changed each file.
func (r *Records) whoWasThere(t *domain.UnsavedTree, u gittrack.Unsaved, wt domain.Record, work map[string][]span) {
	var there []string // every pane that ever used the worktree
	for id, pane := range r.panes {
		if pane.StringProp("worktreeId") == wt.ID {
			there = append(there, id)
		}
	}
	for _, id := range r.links[wt.ID].panes {
		if _, known := r.panes[id]; known && !slices.Contains(there, id) {
			there = append(there, id)
		}
	}
	slices.Sort(there)
	for _, id := range there {
		spans := work[id]
		if len(spans) == 0 {
			continue
		}
		s := spans[len(spans)-1]
		if s.running() {
			if slices.ContainsFunc(t.Panes, func(p domain.WorkPane) bool { return p.ID == id }) {
				t.AtWork = append(t.AtWork, r.workPane(id))
				if t.WorkSince.IsZero() || s.since().Before(t.WorkSince) {
					t.WorkSince = s.since()
				}
			}
		} else if s.until().After(t.LastWork) {
			t.LastWork = s.until()
		}
	}
	for i := range t.List.Files {
		f := &t.List.Files[i]
		f.By = r.changedBy(f.ChangedAt, there, work, u)
	}
}

func (r *Records) workPane(id string) domain.WorkPane {
	return domain.WorkPane{ID: id, Name: r.paneName(id), Status: r.panes[id].StringProp("runStatus")}
}

// changedBy goes by the time of the file alone, so it is never sure.
func (r *Records) changedBy(at time.Time, there []string, work map[string][]span, u gittrack.Unsaved) domain.ChangedBy {
	unknown := func(why string) domain.ChangedBy { return domain.ChangedBy{Sureness: domain.WhoUnknown, Why: why} }
	if at.IsZero() {
		return unknown("the file is gone, and so is the time of its last change")
	}
	if u.GitWrote(at) {
		return unknown("a git command moved this worktree in the same second")
	}
	by := domain.ChangedBy{Sureness: domain.WhoLikely}
	for _, id := range there {
		if slices.ContainsFunc(work[id], func(s span) bool { return s.has(at) }) {
			by.Panes = append(by.Panes, r.workPane(id))
		}
	}
	when := at.Local().Format("15:04")
	if r.now.Sub(at) > 20*time.Hour {
		when = at.Local().Format("2 Jan 15:04")
	}
	switch len(by.Panes) {
	case 0:
		return unknown("no agent that Bright knows of was at work here at " + when)
	case 1:
		by.Why = "the only one at work here at " + when
	case 2:
		by.Sureness, by.Why = domain.WhoSeveral, "both were at work here at "+when
	default:
		by.Sureness, by.Why = domain.WhoSeveral, fmt.Sprintf("all %d were at work here at %s", len(by.Panes), when)
	}
	return by
}
