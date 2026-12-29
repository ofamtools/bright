package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

// dispatchChangedFile answers with lists of changed files and with the diff of one. It only reads.
func (d *Dispatcher) dispatchChangedFile(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if d.store == nil {
		return Result{}, fmt.Errorf("%s: store is nil", actionID)
	}
	recs, err := coordination.Load(ctx, d.store, d.PaneOpen())
	if err != nil {
		return Result{}, err
	}
	if actionID == "changed_file.diff" {
		return d.changedFileDiff(ctx, actionID, args, recs)
	}
	of, err := d.filesOf(ctx, args, recs)
	if err != nil {
		return Result{}, err
	}
	if name := strArg(args, "source"); name != "" {
		from, err := d.listSource(ctx, name, args, recs)
		if err != nil {
			return Result{}, err
		}
		if from.Kind != domain.FilesDirty {
			return rangeFilesOf(ctx, actionID, from)
		}
		of = domain.Ref{Kind: "worktree", ID: from.ID}
	}
	board, err := recs.Dirty(ctx, d.Whereabouts())
	if err != nil {
		return Result{}, err
	}
	if of.ID != "" {
		board.Trees, _ = board.Of(of)
	}
	if boolArg(args, "nobody", false) {
		var left []domain.DirtyTree
		for _, t := range board.Trees {
			if !t.WorkedOn() {
				left = append(left, t)
			}
		}
		board.Trees = left
	}
	counts := board.Counts()
	return Result{ActionID: actionID, Message: counts.Text(), Data: changedFiles{counts, board.Trees, board.Looked, board.ReadAt}}, nil
}

// Whereabouts knows where agents work. There is one, since it remembers what it read.
func (d *Dispatcher) Whereabouts() *coordination.Whereabouts { return d.where }

// changedFiles is the answer of changed_file.list.
type changedFiles struct {
	Counts        domain.DirtyCounts `json:"counts"`
	Worktrees     []domain.DirtyTree `json:"worktrees"`
	WorktreesRead int                `json:"worktreesRead"`
	ReadAt        time.Time          `json:"readAt"`
}

// Table is the answer for reading: a block for each worktree.
func (c changedFiles) Table() string {
	var b strings.Builder
	for _, t := range c.Worktrees {
		about := []string{t.Branch, domain.ShortCwd(t.Path), t.AgentText(c.ReadAt)}
		if t.CommitsN > 0 {
			about = append(about, fmt.Sprintf("commits not pushed: %d", t.CommitsN))
		}
		if len(t.Stashes) > 0 {
			about = append(about, fmt.Sprintf("stashes: %d", len(t.Stashes)))
		}
		if t.Problem != "" {
			about = append(about, t.Problem)
		}
		b.WriteString(strings.Join(about, " · ") + "\n")
		var rows [][]string
		for _, f := range t.List.Files {
			rows = append(rows, []string{" " + f.Letter, f.Path, domain.LinesText(f.Added, f.Removed), f.Staged, f.By.Text(), f.OnlyHere(), domain.Ago(f.ChangedAt, c.ReadAt)})
		}
		if len(rows) > 0 {
			b.WriteString(columns(rows))
		}
		for _, left := range t.List.LeftOut {
			b.WriteString("  not listed: " + left + "\n")
		}
		b.WriteString("\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// filesOf is the one record that the caller asks about, or none for all worktrees.
func (d *Dispatcher) filesOf(ctx context.Context, args map[string]any, recs *coordination.Records) (domain.Ref, error) {
	for _, kind := range []string{"worktree", "pane", "lane", "task", "repo"} {
		if id := strArg(args, kind+"Id"); id != "" {
			ref := domain.Ref{Kind: kind, ID: id}
			_, err := d.store.Get(ctx, ref)
			return ref, err
		}
	}
	if path := strArg(args, "path"); path != "" {
		wt, err := d.worktreeAt(ctx, path, recs)
		return wt.Ref(), err
	}
	return domain.Ref{}, nil
}

func (d *Dispatcher) worktreeAt(ctx context.Context, path string, recs *coordination.Records) (domain.Record, error) {
	dir, err := d.callerFolder(ctx, path, d.currentStorePaneID(ctx))
	if err != nil {
		return domain.Record{}, err
	}
	_, wt, _ := recs.Find(dir)
	if wt.ID == "" {
		return wt, fmt.Errorf("%w: %s", errUntracked, domain.ShortCwd(dir))
	}
	return wt, nil
}

// listSource finds the folder of a list that is given by name. Commits belong to the repo that the
// caller is in, or names with path.
func (d *Dispatcher) listSource(ctx context.Context, name string, args map[string]any, recs *coordination.Records) (domain.FileSource, error) {
	from, err := domain.ParseFileSource(name)
	if err != nil {
		return from, err
	}
	if from.Kind != domain.FilesDirty {
		from.Dir, err = d.callerFolder(ctx, strArg(args, "path"), d.currentStorePaneID(ctx))
		return from, err
	}
	wt, ok := recs.Worktree(from.ID)
	if !ok {
		return from, fmt.Errorf("there is no worktree %s", from.ID)
	}
	return coordination.SourceOf(wt), nil
}

// rangeFilesOf answers with the files of a commit, or between two points.
func rangeFilesOf(ctx context.Context, actionID string, from domain.FileSource) (Result, error) {
	list, err := gittrack.ListFiles(ctx, from)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: strings.TrimSpace(fmt.Sprintf("%d files %s", list.Count, list.LinesText())), Data: rangeFiles{list}}, nil
}

// rangeFiles is a list of files that belongs to commits, not to a worktree.
type rangeFiles struct{ domain.FileList }

// Table is the answer for reading.
func (l rangeFiles) Table() string {
	rows := make([][]string, len(l.Files))
	for i, f := range l.Files {
		was := ""
		if f.OldPath != "" {
			was = "was " + f.OldPath
		}
		rows[i] = []string{f.Letter, f.Path, cmp.Or(f.Uncounted, domain.LinesText(f.Added, f.Removed)), was}
	}
	out := columns(rows)
	for _, left := range l.LeftOut {
		out += "Not complete: " + left + "\n"
	}
	return out
}

func (d *Dispatcher) changedFileDiff(ctx context.Context, actionID string, args map[string]any, recs *coordination.Records) (Result, error) {
	var from domain.FileSource
	var err error
	if name := strArg(args, "source"); name != "" {
		from, err = d.listSource(ctx, name, args, recs)
	} else {
		var wt domain.Record
		wt, err = d.worktreeAt(ctx, strArg(args, "path"), recs)
		from = coordination.SourceOf(wt)
	}
	if err != nil {
		return Result{}, err
	}
	diff, err := gittrack.DiffFile(ctx, from, strArg(args, "file"))
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: diff.Path + " " + cmp.Or(domain.LinesText(diff.Added, diff.Removed), diff.Note), Data: diff}, nil
}
