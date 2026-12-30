// Package tailorpr implements tailored pr.* catalog actions.
package tailorpr

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/ghcli"
)

// ActionIDs returns every catalog action ID handled by tailorpr.
func ActionIDs() []string {
	return []string{"pr.work_reviews", "pr.read_comments", "pr.merge", "pr.fix_checks", "pr.refresh"}
}

// Run executes one tailored pr.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "pr.work_reviews":
		return runPRWorkReviews(ctx, env, args)
	case "pr.read_comments":
		return runPRReadComments(ctx, env, args)
	case "pr.merge":
		return runPRMerge(ctx, env, args)
	case "pr.fix_checks":
		return runPRFixChecks(ctx, env, args)
	case "pr.refresh":
		return runPRRefresh(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown pr tailor action %q", actionID)
	}
}

func settingVal(ctx context.Context, env tailorkit.Env, id string) string {
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(rec.StringProp("value"))
}

func resolvePRCwd(ctx context.Context, env tailorkit.Env, rec domain.Record) string {
	if d := strings.TrimSpace(domain.ResolveCwd(rec.StringProp("cwd"))); d != "" {
		return d
	}
	for _, kv := range [][3]string{
		{"worktree", rec.StringProp("worktreeId"), "path"},
		{"repo", rec.StringProp("repoId"), "path"},
		{"task", rec.StringProp("taskId"), "cwd"},
		{"pane", rec.StringProp("paneId"), "cwd"},
	} {
		if kv[1] == "" {
			continue
		}
		if r, err := env.Store.Get(ctx, domain.Ref{Kind: kv[0], ID: kv[1]}); err == nil {
			if d := strings.TrimSpace(domain.ResolveCwd(r.StringProp(kv[2]))); d != "" {
				return d
			}
		}
	}
	if cfg := strings.TrimSpace(domain.ResolveCwd(settingVal(ctx, env, domain.GHCwdSetting))); cfg != "" {
		return cfg
	}
	wd, _ := os.Getwd()
	return wd
}

func prTargetArgs(rec domain.Record, sub ...string) (target string, ghArgs []string, err error) {
	num := strings.TrimSpace(rec.StringProp("number"))
	if num == "0" {
		num = ""
	}
	repo := strings.TrimSpace(rec.StringProp("repo"))
	target = cmp.Or(num, strings.TrimSpace(rec.StringProp("url")), strings.TrimSpace(rec.StringProp("branch")))
	if target == "" {
		return "", nil, fmt.Errorf("PR %q has no number, url, or branch", rec.Title())
	}
	ghArgs = append([]string{}, sub...)
	ghArgs = append(ghArgs, target)
	if repo != "" && !strings.HasPrefix(target, "http") {
		ghArgs = append(ghArgs, "-R", repo)
	}
	return target, ghArgs, nil
}

func runGH(ctx context.Context, env tailorkit.Env, dir string, ghArgs ...string) ([]byte, error) {
	cfg := ghcli.Config{
		Bin:       settingVal(ctx, env, domain.GHBinSetting),
		Cwd:       settingVal(ctx, env, domain.GHCwdSetting),
		ConfigDir: settingVal(ctx, env, domain.GHConfigDirSetting),
		Host:      settingVal(ctx, env, domain.GHHostSetting),
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd, bin, err := ghcli.Command(cmdCtx, cfg, dir, ghArgs...)
	if err != nil {
		return nil, err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("gh %s (bin=%s): %s (%w)", strings.Join(ghArgs, " "), bin, strings.TrimSpace(string(out)), err)
	}
	return out, nil
}

func fetchPRComments(ctx context.Context, env tailorkit.Env, rec domain.Record, limit int) ([]map[string]any, [][]string, error) {
	cells := [][]string{{"AUTHOR", "KIND", "STATE", "BODY"}}
	if domain.Env("NO_EXEC") == "1" {
		return []map[string]any{}, cells, nil
	}
	_, ghArgs, err := prTargetArgs(rec, "pr", "view")
	if err != nil {
		return nil, nil, err
	}
	ghArgs = append(ghArgs, "--json", "comments,reviews")
	raw, err := runGH(ctx, env, resolvePRCwd(ctx, env, rec), ghArgs...)
	if err != nil {
		return nil, nil, err
	}
	var payload struct {
		Comments []struct {
			Author    struct{ Login string } `json:"author"`
			Body      string                 `json:"body"`
			CreatedAt string                 `json:"createdAt"`
		} `json:"comments"`
		Reviews []struct {
			Author      struct{ Login string } `json:"author"`
			Body        string                 `json:"body"`
			State       string                 `json:"state"`
			SubmittedAt string                 `json:"submittedAt"`
		} `json:"reviews"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, err
	}
	var items []map[string]any
	add := func(author, kind, state, ts, body string) {
		if len(items) >= limit || (strings.TrimSpace(body) == "" && state == "") {
			return
		}
		items = append(items, map[string]any{
			"author": cmp.Or(author, "unknown"), "kind": kind, "state": state, "at": ts, "body": strings.TrimSpace(body),
		})
		cells = append(cells, []string{cmp.Or(author, "unknown"), kind, cmp.Or(state, "-"), tailorkit.CompactPreview(body, 80)})
	}
	for _, r := range payload.Reviews {
		add(r.Author.Login, "review", r.State, r.SubmittedAt, r.Body)
	}
	for _, c := range payload.Comments {
		add(c.Author.Login, "comment", "", c.CreatedAt, c.Body)
	}
	return items, cells, nil
}

func runPRReadComments(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pr.read_comments", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pr, err := env.Store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	limit := max(1, tailorkit.IntArg(args, "limit", 50))
	items, cells, err := fetchPRComments(ctx, env, pr, limit)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%d comment/review item(s) on %s", len(items), pr.Title()),
		Data:    tailorkit.Listing{Fields: map[string]any{"prId": id, "count": len(items), "comments": items}, Cells: cells},
	}, nil
}

func spawnPRWorker(ctx context.Context, env tailorkit.Env, pr domain.Record, titlePrefix, prompt, edge string, args map[string]any) (tailorkit.Outcome, error) {
	spawnArgs := map[string]any{"title": titlePrefix + pr.Title(), "cwd": resolvePRCwd(ctx, env, pr), "prompt": prompt}
	for _, kv := range [][2]string{{"harness", tailorkit.StrArg(args, "harness")}, {"profileId", tailorkit.StrArg(args, "profileId")}, {"taskId", pr.StringProp("taskId")}} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), edge, pr.Ref(), nil)
	}
	return res, nil
}

func runPRWorkReviews(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pr.work_reviews", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pr, err := env.Store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	items, _, _ := fetchPRComments(ctx, env, pr, 25)
	var b strings.Builder
	fmt.Fprintf(&b, "Address the review comments on PR %q (%s, branch %s).\n", pr.Title(), cmp.Or(pr.StringProp("url"), pr.ID), cmp.Or(pr.StringProp("branch"), "current"))
	if len(items) > 0 {
		b.WriteString("\nRecent review comments:\n")
		for i, it := range items {
			fmt.Fprintf(&b, "%d. [%s · %s] %s\n", i+1, it["author"], cmp.Or(domain.FormatValue(it["state"]), domain.FormatValue(it["kind"])), it["body"])
		}
	}
	if extra := tailorkit.StrArg(args, "instructions"); extra != "" {
		fmt.Fprintf(&b, "\nAdditional instructions:\n%s\n", extra)
	}
	res, err := spawnPRWorker(ctx, env, pr, "Reviews · ", strings.TrimSpace(b.String()), "reviews", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Spawned agent to address %d review item(s) on %s", len(items), pr.Title()),
		Done:     map[string]any{"prId": id, "commentCount": len(items), "pane": res.Done},
		UIEffect: "focus_agents",
		Warnings: res.Warnings,
	}, nil
}

func runPRMerge(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pr.merge", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pr, err := env.Store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	method := cmp.Or(strings.ToLower(tailorkit.StrArg(args, "method")), "squash")
	if method != "squash" && method != "merge" && method != "rebase" {
		return tailorkit.Outcome{}, fmt.Errorf("unsupported merge method %q (expected squash, merge, or rebase)", method)
	}
	delBranch := tailorkit.BoolArg(args, "deleteBranch", false)
	autoMerge := tailorkit.BoolArg(args, "auto", false)
	out := "[BRIGHT_NO_EXEC=1] skipped gh pr merge"
	if domain.Env("NO_EXEC") != "1" {
		_, ghArgs, err := prTargetArgs(pr, "pr", "merge")
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		ghArgs = append(ghArgs, "--"+method)
		if delBranch {
			ghArgs = append(ghArgs, "--delete-branch")
		}
		if autoMerge {
			ghArgs = append(ghArgs, "--auto")
		}
		raw, err := runGH(ctx, env, resolvePRCwd(ctx, env, pr), ghArgs...)
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		out = strings.TrimSpace(string(raw))
	}
	nextStatus := "merged"
	if autoMerge {
		nextStatus = "open"
	}
	updated, err := env.Store.Patch(ctx, pr.Ref(), map[string]any{"status": nextStatus})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Merged PR %s (%s)", pr.Title(), method),
		Done:    map[string]any{"pr": updated, "method": method, "auto": autoMerge, "output": out},
	}, nil
}

func runPRFixChecks(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pr.fix_checks", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pr, err := env.Store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var failing []string
	if domain.Env("NO_EXEC") != "1" {
		if _, ghArgs, perr := prTargetArgs(pr, "pr", "checks"); perr == nil {
			ghArgs = append(ghArgs, "--json", "name,state,bucket,link")
			if raw, gerr := runGH(ctx, env, resolvePRCwd(ctx, env, pr), ghArgs...); gerr == nil {
				var checks []struct{ Name, State, Bucket, Link string }
				if json.Unmarshal(raw, &checks) == nil {
					for _, c := range checks {
						if b := strings.ToLower(c.Bucket); b == "fail" || b == "cancel" {
							failing = append(failing, fmt.Sprintf("- %s (%s): %s", c.Name, c.State, c.Link))
						}
					}
				}
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Diagnose and fix the failing CI checks on PR %q (%s, branch %s).\n", pr.Title(), cmp.Or(pr.StringProp("url"), pr.ID), cmp.Or(pr.StringProp("branch"), "current"))
	if len(failing) > 0 {
		fmt.Fprintf(&b, "\nFailing checks:\n%s\n", strings.Join(failing, "\n"))
	}
	if extra := tailorkit.StrArg(args, "instructions"); extra != "" {
		fmt.Fprintf(&b, "\nAdditional instructions:\n%s\n", extra)
	}
	res, err := spawnPRWorker(ctx, env, pr, "Fix CI · ", strings.TrimSpace(b.String()), "works_on", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Spawned agent to fix CI checks on %s (%d failing check(s) found)", pr.Title(), len(failing)),
		Done:     map[string]any{"prId": id, "failingChecks": failing, "pane": res.Done},
		UIEffect: "focus_agents",
		Warnings: res.Warnings,
	}, nil
}

func runPRRefresh(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id := tailorkit.StrArg(args, "id")
	if id == "" {
		res, err := env.Execute(ctx, "prs.read_now", map[string]any{})
		return tailorkit.Outcome{Message: res.Message, Done: res.Done}, err
	}
	pr, err := env.Store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Execute(ctx, "prs.read_now", map[string]any{})
	if domain.Env("NO_EXEC") == "1" {
		return tailorkit.Outcome{Message: "Triggered refresh for " + pr.Title(), Done: pr}, nil
	}
	_, ghArgs, err := prTargetArgs(pr, "pr", "view")
	if err != nil {
		return tailorkit.Outcome{Message: "Queued background refresh for " + pr.Title(), Done: pr}, nil
	}
	ghArgs = append(ghArgs, "--json", "state,isDraft,reviewDecision,mergeable,url,statusCheckRollup")
	raw, err := runGH(ctx, env, resolvePRCwd(ctx, env, pr), ghArgs...)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var view struct {
		State          string `json:"state"`
		IsDraft        bool   `json:"isDraft"`
		ReviewDecision string `json:"reviewDecision"`
		Mergeable      string `json:"mergeable"`
		URL            string `json:"url"`
		Checks         []struct {
			Conclusion string `json:"conclusion"`
			Status     string `json:"status"`
		} `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return tailorkit.Outcome{}, err
	}
	failed, pending := 0, 0
	for _, c := range view.Checks {
		concl := strings.ToUpper(c.Conclusion)
		if concl == "FAILURE" || concl == "CANCELLED" || concl == "TIMED_OUT" {
			failed++
		} else if strings.ToUpper(c.Status) != "COMPLETED" && concl == "" {
			pending++
		}
	}
	checksState := "passing"
	if failed > 0 {
		checksState = "failing"
	} else if pending > 0 || len(view.Checks) == 0 {
		checksState = "pending"
	}
	patch := map[string]any{
		"status":         strings.ToLower(cmp.Or(view.State, pr.StringProp("status"))),
		"draft":          view.IsDraft,
		"reviewDecision": view.ReviewDecision,
		"mergeable":      view.Mergeable,
		"checks":         checksState,
		"checksFailed":   failed,
		"checksPending":  pending,
		"checksTotal":    len(view.Checks),
	}
	if view.URL != "" {
		patch["url"] = view.URL
	}
	updated, err := env.Store.Patch(ctx, pr.Ref(), patch)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Refreshed %s (status=%s checks=%s review=%s)", updated.Title(), updated.StringProp("status"), checksState, cmp.Or(view.ReviewDecision, "-")),
		Done:    updated,
	}, nil
}
