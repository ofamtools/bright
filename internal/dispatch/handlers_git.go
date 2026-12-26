package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/gittrack"
	"bright/internal/pipeline"
)

// handleWorktreeRegister records a worktree for a pipeline run or an agent. Git says what the
// worktree is; the caller adds whose it is and whether it may be cleaned up by itself.
func (d *Dispatcher) handleWorktreeRegister(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	wtPath := domain.ResolveCwd(strArg(args, "path"))
	branch := strings.TrimSpace(strArg(args, "branch"))
	if wtPath == "" || branch == "" {
		return Result{}, errors.New("path and branch are required")
	}
	if abs, err := filepath.Abs(wtPath); err == nil {
		wtPath = abs
	}
	runID := cmp.Or(strArg(args, "runId"), strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID")))
	taskID := cmp.Or(strArg(args, "taskId"), strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")))
	synced, err := d.git.Sync(ctx, gittrack.Request{Dir: wtPath, Force: true, Touches: []gittrack.Touch{{
		Pane: d.currentStorePaneID(ctx), Lane: strings.TrimSpace(os.Getenv("BRIGHT_LANE_ID")), Task: taskID, Run: runID, Dir: wtPath, Made: true,
	}}})
	if err != nil {
		return Result{}, fmt.Errorf("register %s: %w", wtPath, err)
	}
	wtRec, found := synced.At(wtPath)
	if !found {
		return Result{}, fmt.Errorf("%s is not the top folder of a git worktree", wtPath)
	}
	repoRec := synced.Repo
	branch = cmp.Or(wtRec.StringProp("branch"), branch)

	patch := map[string]any{"autoDelete": boolArg(args, "autoDelete", true)}
	if base := strings.TrimSpace(strArg(args, "baseBranch")); base != "" {
		patch["baseBranch"] = base
	}
	if runID != "" {
		patch["runId"] = runID
	}
	own, there := worktreeForRun(ctx, wtRec, runID)
	if own {
		patch["madeForRun"] = runID
	}
	if taskID != "" {
		patch["taskId"] = taskID
	}
	if wtRec, err = d.store.Patch(ctx, wtRec.Ref(), patch); err != nil {
		return Result{}, err
	}
	d.applyInheritedProjects(ctx, repoRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "run", ID: runID})
	d.applyInheritedProjects(ctx, wtRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "run", ID: runID}, repoRec.Ref())

	// Patch the active pipeline run, so later stages run in the worktree and their artifacts
	// belong to it.
	if runID != "" {
		runRef := domain.Ref{Kind: "run", ID: runID}
		if runRec, rerr := d.store.Get(ctx, runRef); rerr == nil {
			if taskID == "" {
				if taskID = runRec.StringProp("taskId"); taskID != "" {
					_, _ = d.store.SetProperty(ctx, wtRec.Ref(), "taskId", taskID)
				}
			}
			_, _ = d.store.Patch(ctx, runRef, map[string]any{
				"repoId":       repoRec.ID,
				"worktreeId":   wtRec.ID,
				"worktreePath": wtRec.StringProp("path"),
				"branch":       branch,
			})
			// Documents this run made earlier belong to the worktree and repo too.
			docs, _ := d.store.List(ctx, domain.Query{Kind: "document", Filters: map[string]string{"runId": runID}})
			for _, doc := range docs {
				_, _ = d.store.Patch(ctx, doc.Ref(), map[string]any{
					"worktreeId": wtRec.ID,
					"repoId":     repoRec.ID,
				})
				_, _ = d.store.Relate(ctx, wtRec.Ref(), EdgeHasArtifact, doc.Ref(), nil)
				_, _ = d.store.Relate(ctx, repoRec.Ref(), EdgeHasArtifact, doc.Ref(), nil)
			}
		}
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Registered worktree %s (%s at %s)%s", wtRec.ID, branch, wtRec.StringProp("path"), there),
		Data:     map[string]any{"worktree": wtRec, "repo": repoRec},
	}, nil
}

// worktreeForRun decides whether a run gets a worktree for itself, so that its commits take all
// that is in it. That is so when nothing is in it yet that somebody could miss, and no other run
// has it. text says it, with the number of files that were there before.
func worktreeForRun(ctx context.Context, wt domain.Record, runID string) (own bool, text string) {
	n, err := pipeline.CountUncommitted(ctx, wt.StringProp("path"))
	text = fmt.Sprintf(". Files in it that are not committed: %d", n)
	if err != nil {
		text = ". What is not committed in it cannot be read: " + err.Error()
	}
	if runID == "" {
		return false, text
	}
	other := wt.StringProp("madeForRun")
	switch {
	case other == runID:
		return true, text + ". It is there for this run: a step that commits takes everything in it"
	case wt.BoolProp("mainCheckout"):
		text += ". It is shared, because it is the main checkout"
	case other != "":
		text += ". It is shared, because the run " + other + " has it"
	case err != nil || n > 0:
		text += ". It is shared, because of what is in it already"
	default:
		return true, text + ". It is there for this run: a step that commits takes everything in it"
	}
	return false, text + ": a step that commits takes only what changed while a step was at work"
}

// worktreeRow is one line of what repo.sync answers.
type worktreeRow struct {
	ID           string `json:"id"`
	Repo         string `json:"repo"`
	Branch       string `json:"branch"`
	WorkDone     bool   `json:"workDone"`
	Merged       bool   `json:"merged"`
	CommitsAhead int    `json:"commitsAhead"`
	Dirty        bool   `json:"dirty"`
	Path         string `json:"path"`
}

type worktreeRows []worktreeRow

// Table is the text the CLI prints.
func (rows worktreeRows) Table() string {
	var b strings.Builder
	line := func(cells ...any) {
		fmt.Fprintf(&b, "%-14s  %-20.20s  %-36.36s  %-9s  %-6s  %5v  %-5s  %s\n", cells...)
	}
	yes := func(v bool) string {
		if v {
			return "yes"
		}
		return "-"
	}
	line("ID", "REPO", "BRANCH", "WORK DONE", "MERGED", "AHEAD", "DIRTY", "PATH")
	for _, r := range rows {
		line(r.ID, r.Repo, cmp.Or(r.Branch, "(detached)"), yes(r.WorkDone), yes(r.Merged), r.CommitsAhead, yes(r.Dirty), domain.ShortCwd(r.Path))
	}
	return b.String()
}

func (d *Dispatcher) syncRepos(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	var dirs []string
	one := true
	if path := domain.ResolveCwd(strArg(args, "path")); path != "" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return Result{}, err
		}
		dirs = []string{abs}
	} else if id := strArg(args, "id"); id != "" {
		repo, err := d.store.Get(ctx, domain.Ref{Kind: "repo", ID: id})
		if err != nil {
			return Result{}, err
		}
		dirs = []string{repo.StringProp("path")}
	} else {
		one = false
		repos, err := d.store.List(ctx, domain.Query{Kind: "repo"})
		if err != nil {
			return Result{}, err
		}
		for _, repo := range repos {
			if repo.StringProp("status") != "archived" {
				dirs = append(dirs, repo.StringProp("path"))
			}
		}
	}
	rows, changed, synced := worktreeRows{}, 0, 0
	var skipped []string
	for _, dir := range dirs {
		got, err := d.git.Sync(ctx, gittrack.Request{Dir: dir, Force: one})
		if err != nil {
			if one || ctx.Err() != nil {
				return Result{}, fmt.Errorf("sync %s: %w", dir, err)
			}
			skipped = append(skipped, fmt.Sprintf("%s: %v", dir, err))
			continue
		}
		synced++
		changed += got.Changed
		for _, wt := range got.Worktrees {
			rows = append(rows, worktreeRow{
				ID: wt.ID, Repo: got.Repo.Title(), Branch: wt.StringProp("branch"), WorkDone: wt.BoolProp("workDone"), Merged: wt.BoolProp("merged"),
				CommitsAhead: wt.IntProp("commitsAhead"), Dirty: wt.BoolProp("dirty"), Path: wt.StringProp("path"),
			})
		}
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Synced %d repo(s) with %d worktree(s), %d change(s)", synced, len(rows), changed),
		Data:     rows,
		Warnings: skipped,
	}, nil
}

func (d *Dispatcher) linkWorktree(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	wt, err := d.store.Get(ctx, domain.Ref{Kind: "worktree", ID: strArg(args, "id")})
	if err != nil {
		return Result{}, err
	}
	var done []string
	for _, kind := range []string{"task", "lane", "pane"} {
		id := strArg(args, kind+"Id")
		if id == "" {
			continue
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
		if err != nil {
			return Result{}, err
		}
		if actionID == "worktree.link" {
			err = d.addWorktreeLink(ctx, wt, rec)
		} else {
			err = d.removeWorktreeLink(ctx, wt, rec)
		}
		if err != nil {
			return Result{}, err
		}
		done = append(done, fmt.Sprintf("%s %s", kind, rec.Title()))
	}
	if len(done) == 0 {
		return Result{}, errors.New("give a taskId, laneId or paneId")
	}
	word := "Linked %s to %s"
	if actionID == "worktree.unlink" {
		word = "Unlinked %s from %s"
	}
	wt, err = d.store.Get(ctx, wt.Ref())
	return Result{ActionID: actionID, Message: fmt.Sprintf(word, wt.Title(), strings.Join(done, ", ")), Data: wt}, err
}

func (d *Dispatcher) addWorktreeLink(ctx context.Context, wt, rec domain.Record) error {
	from, edge, ref, prop, value := rec.Ref(), gittrack.EdgeUsesWorktree, rec, "worktreeId", wt.ID
	if rec.Kind == "task" {
		edge, ref, prop, value = gittrack.EdgeHasArtifact, wt, "taskId", rec.ID
	}
	if _, err := d.store.Relate(ctx, from, edge, wt.Ref(), nil); err != nil {
		return err
	}
	if ref.StringProp(prop) != "" {
		return nil
	}
	_, err := d.store.SetProperty(ctx, ref.Ref(), prop, value)
	return err
}

func (d *Dispatcher) removeWorktreeLink(ctx context.Context, wt, rec domain.Record) error {
	if rec.Kind == "task" {
		d.detachRecordFromTask(ctx, wt, rec.Ref())
		return nil
	}
	if err := d.store.Unrelate(ctx, rec.Ref(), gittrack.EdgeUsesWorktree, wt.Ref()); err != nil {
		return err
	}
	if rec.StringProp("worktreeId") != wt.ID {
		return nil
	}
	patch := map[string]any{"worktreeId": ""}
	if rec.Kind == "lane" && rec.StringProp("branch") == wt.StringProp("branch") {
		patch["branch"] = ""
	}
	_, err := d.store.Patch(ctx, rec.Ref(), patch)
	return err
}
