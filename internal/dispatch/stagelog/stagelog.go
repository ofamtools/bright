// Package stagelog dispatches coordination stage-log actions (coordination.stage,
// coordination.log_issue, coordination.resolve_issue, coordination.stages).
package stagelog

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/stagelog"
	"ofam.dev/mabuchii/internal/store"
)

// Outcome is the dispatch result payload mapped into dispatch.Result.
type Outcome struct {
	Message  string
	Done     any
	Data     any
	Warnings []string
}

// Run executes one coordination stage-log action.
func Run(ctx context.Context, st *store.Store, callerPaneID, actionID string, args map[string]any) (Outcome, error) {
	if st == nil {
		return Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "coordination.stage":
		return runStage(ctx, st, callerPaneID, args)
	case "coordination.log_issue":
		return runLogIssue(ctx, st, callerPaneID, args)
	case "coordination.resolve_issue":
		return runResolveIssue(ctx, st, args)
	case "coordination.stages":
		return runStages(ctx, st, callerPaneID, args)
	default:
		return Outcome{}, fmt.Errorf("unknown stage log action %q", actionID)
	}
}

type inferredContext struct {
	paneID, laneID, taskID, projectID, repo string
}

// inferContext fills in what the caller did not say. A named lane says more about its task than the
// pane does, and the caller's environment counts last, and only for the caller's own work.
func inferContext(ctx context.Context, st *store.Store, callerPaneID string, args map[string]any) inferredContext {
	callerPaneID = strings.TrimSpace(callerPaneID)
	c := inferredContext{
		paneID:    cmp.Or(strArg(args, "paneId"), callerPaneID),
		laneID:    strArg(args, "laneId"),
		taskID:    strArg(args, "taskId"),
		projectID: strArg(args, "projectId"),
	}
	takeFrom := func(rec domain.Record) {
		c.taskID = cmp.Or(c.taskID, rec.StringProp("taskId"))
		c.projectID = cmp.Or(c.projectID, rec.StringProp("projectId"))
	}
	takeLane := func() {
		if lane, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: c.laneID}); err == nil {
			takeFrom(lane)
		}
	}
	own := c.paneID == callerPaneID
	if c.laneID != "" {
		takeLane()
	}
	var paneDir string
	if c.paneID != "" {
		if pane, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: c.paneID}); err == nil {
			paneLane := pane.StringProp("laneId")
			own = own && (c.laneID == "" || c.laneID == paneLane)
			if c.laneID == "" || c.laneID == paneLane || strArg(args, "paneId") != "" {
				takeFrom(pane)
			}
			if c.laneID == "" && paneLane != "" {
				c.laneID = paneLane
				takeLane()
			}
			if wtID := pane.StringProp("worktreeId"); wtID != "" {
				if wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: wtID}); err == nil {
					paneDir = wt.StringProp("path")
				}
			}
			paneDir = cmp.Or(paneDir, pane.StringProp("cwd"))
		}
	} else if c.laneID != "" {
		own = false
	}
	if c.laneID == "" && c.paneID != "" {
		if lanes, err := st.List(ctx, domain.Query{Kind: "lane"}); err == nil {
			var open []domain.Record
			for _, l := range lanes {
				owner := cmp.Or(l.StringProp("paneId"), l.StringProp("orchestratorPaneId"))
				if owner == c.paneID && domain.OpenLaneStatus(domain.LaneStatus(l)) {
					open = append(open, l)
				}
			}
			if len(open) == 1 {
				c.laneID = open[0].ID
				takeFrom(open[0])
			}
		}
	}
	if own {
		c.taskID = cmp.Or(c.taskID, strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")))
	}
	if c.projectID == "" && c.taskID != "" {
		if task, err := st.Get(ctx, domain.Ref{Kind: "task", ID: c.taskID}); err == nil {
			c.projectID = task.StringProp("projectId")
		}
	}
	if own {
		c.projectID = cmp.Or(c.projectID, strings.TrimSpace(os.Getenv("BRIGHT_PROJECT_ID")))
	}
	dir := domain.ResolveCwd(strArg(args, "path"))
	if dir == "" {
		dir = domain.ResolveCwd(paneDir)
	}
	if dir == "" {
		if wd, err := os.Getwd(); err == nil {
			dir = wd
		}
	}
	repoName, repoProj := resolveRepo(ctx, st, dir)
	c.repo = repoName
	c.projectID = cmp.Or(c.projectID, repoProj)
	return c
}

func resolveRepo(ctx context.Context, st *store.Store, dir string) (name, projectID string) {
	dir = gittrack.Canonical(domain.ResolveCwd(dir))
	if dir == "" {
		return "", ""
	}
	inside := func(path string) bool {
		path = gittrack.Canonical(domain.ResolveCwd(path))
		return path != "" && (dir == path || strings.HasPrefix(dir, strings.TrimSuffix(path, "/")+"/"))
	}
	var wtRepoID string
	if wts, err := st.List(ctx, domain.Query{Kind: "worktree"}); err == nil {
		bestLen := 0
		for _, wt := range wts {
			p := wt.StringProp("path")
			if wt.StringProp("status") != "removed" && inside(p) && len(p) > bestLen {
				wtRepoID, bestLen = wt.StringProp("repoId"), len(p)
			}
		}
	}
	if repos, err := st.List(ctx, domain.Query{Kind: "repo"}); err == nil {
		bestLen := 0
		var matched domain.Record
		for _, r := range repos {
			p := r.StringProp("path")
			if (wtRepoID != "" && r.ID == wtRepoID) || (wtRepoID == "" && inside(p) && len(p) > bestLen) {
				matched, bestLen = r, len(p)
			}
		}
		if matched.ID != "" {
			return matched.Title(), matched.StringProp("projectId")
		}
	}
	return filepath.Base(dir), ""
}

func runStage(ctx context.Context, st *store.Store, callerPaneID string, args map[string]any) (Outcome, error) {
	inf := inferContext(ctx, st, callerPaneID, args)
	res, err := stagelog.Enter(ctx, st, stagelog.EnterInput{
		Stage: strArg(args, "stage"), Title: strArg(args, "title"), Body: strArg(args, "body"),
		PaneID: inf.paneID, LaneID: inf.laneID, TaskID: inf.taskID, ProjectID: inf.projectID, Repo: inf.repo,
		Now: time.Now(),
	})
	if err != nil {
		return Outcome{}, err
	}
	var msg string
	if res.Stage == stagelog.StageIdle {
		if len(res.Superseded) > 0 {
			msg = fmt.Sprintf("Stage -> idle (closed %d active stage(s)) [%s]", len(res.Superseded), res.Log.Ref())
		} else {
			msg = fmt.Sprintf("Stage -> idle [%s]", res.Log.Ref())
		}
	} else {
		msg = fmt.Sprintf("Stage -> %s: %s", res.Stage, res.Log.Title())
		if len(res.Superseded) > 0 {
			msg += fmt.Sprintf(" (superseded %d prior)", len(res.Superseded))
		}
		msg += fmt.Sprintf(" [%s]", res.Log.Ref())
	}
	return Outcome{Message: msg, Done: res, Data: res.Log}, nil
}

func runLogIssue(ctx context.Context, st *store.Store, callerPaneID string, args map[string]any) (Outcome, error) {
	inf := inferContext(ctx, st, callerPaneID, args)
	rec, err := stagelog.LogIssue(ctx, st, stagelog.IssueInput{
		Title: strArg(args, "title"), Severity: strArg(args, "severity"), Stage: strArg(args, "stage"),
		Body: strArg(args, "body"), PaneID: inf.paneID, LaneID: inf.laneID,
		TaskID: inf.taskID, ProjectID: inf.projectID, Repo: inf.repo, Now: time.Now(),
	})
	if err != nil {
		return Outcome{}, err
	}
	where := ""
	if s := rec.StringProp("stage"); s != "" {
		where = " in " + s
	}
	msg := fmt.Sprintf("Logged %s issue%s: %s [%s]", rec.StringProp("severity"), where, rec.Title(), rec.Ref())
	return Outcome{Message: msg, Done: rec, Data: rec}, nil
}

func runResolveIssue(ctx context.Context, st *store.Store, args map[string]any) (Outcome, error) {
	rec, err := stagelog.ResolveIssue(ctx, st, strArg(args, "id"), strArg(args, "note"), time.Now())
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Message: fmt.Sprintf("Resolved issue: %s [%s]", rec.Title(), rec.Ref()), Done: rec, Data: rec}, nil
}

func runStages(ctx context.Context, st *store.Store, _ string, args map[string]any) (Outcome, error) {
	repo := ""
	if path := strArg(args, "path"); path != "" {
		repo, _ = resolveRepo(ctx, st, path)
	}
	board, err := BuildBoard(ctx, st, BoardFilter{
		Stage: strArg(args, "stage"), Kind: strArg(args, "kind"), Repo: repo,
		All: boolArg(args, "all", false), Now: time.Now(),
	})
	if err != nil {
		return Outcome{}, err
	}
	msg := fmt.Sprintf("%d active agent(s) across %d stage(s), %d open issue(s)", board.ActiveCount, len(board.Stages), board.IssueCount)
	return Outcome{Message: msg, Data: board}, nil
}

func strArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(domain.FormatValue(v))
}

func boolArg(args map[string]any, key string, fallback bool) bool {
	if args == nil {
		return fallback
	}
	v, ok := args[key]
	if !ok || v == nil {
		return fallback
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return fallback
}
