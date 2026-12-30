package tailortasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

func runLaneCompleteTree(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("lane.complete_tree", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	root, err := env.Store.Get(ctx, domain.Ref{Kind: "lane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	allLanes, err := env.Store.List(ctx, domain.Query{Kind: "lane", Limit: 5000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	active := make([]domain.Record, 0, len(allLanes))
	for _, l := range allLanes {
		if !l.BoolProp("archived") {
			active = append(active, l)
		}
	}
	forest := domain.BuildLaneForest(active)
	nodes := forest.PostOrder(id)
	if len(nodes) == 0 {
		nodes = []domain.Record{root}
	}
	summary := tailorkit.StrArg(args, "summary")
	completedIDs := make([]string, 0, len(nodes))
	for _, n := range nodes {
		patch := map[string]any{"laneStatus": "done"}
		if n.ID == id && summary != "" {
			patch["summary"] = summary
		}
		if _, err := env.Store.Patch(ctx, n.Ref(), patch); err != nil {
			return tailorkit.Outcome{}, err
		}
		completedIDs = append(completedIDs, n.ID)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Marked lane %s and %d sublane(s) done", root.Title(), max(0, len(completedIDs)-1)),
		Done: map[string]any{
			"rootId":         id,
			"completedCount": len(completedIDs),
			"completedIds":   completedIDs,
		},
	}, nil
}

func runLaneAskProgress(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("lane.ask_progress", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	lane, err := env.Store.Get(ctx, domain.Ref{Kind: "lane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID := strings.TrimSpace(lane.StringProp("paneId"))
	if paneID == "" {
		if rels, rerr := env.Store.Related(ctx, lane.Ref(), "claims"); rerr == nil {
			for _, rel := range rels {
				if other := tailorkit.OtherEnd(rel, lane.Ref()); other.Kind == "pane" {
					paneID = other.ID
					break
				}
			}
		}
	}
	if paneID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("lane %q has no linked agent pane", lane.Title())
	}
	q := tailorkit.StrArg(args, "question")
	if q == "" {
		q = fmt.Sprintf("Quick progress check on lane %q (`%s`): what is done so far, what remains, and are you blocked on anything?", lane.Title(), lane.ID)
	}
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": q})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Asked %s for progress on %s", paneID, lane.Title()),
		Done:     map[string]any{"laneId": id, "paneId": paneID, "question": q, "send": res.Done},
		Warnings: res.Warnings,
	}, nil
}

func runLaneStartAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("lane.start_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	lane, err := env.Store.Get(ctx, domain.Ref{Kind: "lane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cwd := domain.ResolveCwd(tailorkit.StrArg(args, "cwd"))
	if cwd == "" {
		cwd = resolveLaneCwd(ctx, env, lane)
	}
	taskID := strings.TrimSpace(lane.StringProp("taskId"))
	projID := strings.TrimSpace(lane.StringProp("projectId"))
	if projID == "" && env.RecordProjects != nil {
		if projs := env.RecordProjects(ctx, lane.Ref()); len(projs) > 0 {
			projID = projs[0]
		}
	}
	prompt := tailorkit.StrArg(args, "prompt")
	if prompt == "" {
		var b strings.Builder
		fmt.Fprintf(&b, "Work on lane %q (`%s`).", lane.Title(), lane.ID)
		if sum := strings.TrimSpace(lane.StringProp("summary")); sum != "" {
			fmt.Fprintf(&b, "\n\nSummary: %s", sum)
		}
		if taskID != "" {
			fmt.Fprintf(&b, "\nLinked task: `%s`", taskID)
		}
		prompt = b.String()
	}
	spawnArgs := map[string]any{
		"title":  lane.Title(),
		"laneId": lane.ID,
		"prompt": prompt,
	}
	for _, kv := range [][2]string{
		{"cwd", cwd},
		{"taskId", taskID},
		{"projectId", projID},
		{"orchestratorPaneId", strings.TrimSpace(lane.StringProp("orchestratorPaneId"))},
		{"harness", tailorkit.StrArg(args, "harness")},
		{"profileId", tailorkit.StrArg(args, "profileId")},
		{"model", tailorkit.StrArg(args, "model")},
	} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneRec, ok := res.Done.(domain.Record)
	if !ok {
		return tailorkit.Outcome{}, errors.New("pane.spawn did not return a pane record")
	}
	updatedLane, err := env.Store.Patch(ctx, lane.Ref(), map[string]any{
		"paneId":     paneRec.ID,
		"laneStatus": "running",
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, paneRec.Ref(), "claims", lane.Ref(), nil)
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Started agent %s on lane %s", paneRec.ID, lane.Title()),
		Done:     map[string]any{"lane": updatedLane, "pane": paneRec, "cwd": cmp.Or(cwd, paneRec.StringProp("cwd"))},
		Warnings: res.Warnings,
	}, nil
}

func resolveLaneCwd(ctx context.Context, env tailorkit.Env, lane domain.Record) string {
	wtID := strings.TrimSpace(lane.StringProp("worktreeId"))
	if wtID == "" {
		if rels, err := env.Store.Related(ctx, lane.Ref(), "uses_worktree"); err == nil {
			for _, rel := range rels {
				if other := tailorkit.OtherEnd(rel, lane.Ref()); other.Kind == "worktree" {
					wtID = other.ID
					break
				}
			}
		}
	}
	if wtID != "" {
		if wt, err := env.Store.Get(ctx, domain.Ref{Kind: "worktree", ID: wtID}); err == nil {
			if p := domain.ResolveCwd(wt.StringProp("path")); p != "" {
				return p
			}
		}
	}
	if tid := strings.TrimSpace(lane.StringProp("taskId")); tid != "" {
		if tk, err := env.Store.Get(ctx, domain.Ref{Kind: "task", ID: tid}); err == nil {
			if p := domain.ResolveCwd(tk.StringProp("cwd")); p != "" {
				return p
			}
		}
	}
	if env.RecordProjects != nil && env.ProjectCwd != nil {
		return domain.ResolveCwd(env.ProjectCwd(ctx, env.RecordProjects(ctx, lane.Ref())))
	}
	return ""
}
