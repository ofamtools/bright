// Package tailorgit implements tailored repo.* and worktree.* catalog actions.
package tailorgit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionIDs returns every catalog action ID handled by tailorgit.
func ActionIDs() []string {
	return []string{
		"repo.open_github", "repo.fetch", "repo.recent_commits",
		"repo.open_pane", "repo.create_worktree",
		"worktree.cleanup_clean_merged", "worktree.commits_ahead",
		"worktree.push", "worktree.update_from_main",
		"worktree.merge_to_main", "worktree.open_pane",
	}
}

// Run executes one tailored repo.* or worktree.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "repo.open_github":
		return runRepoOpenGitHub(ctx, env, args)
	case "repo.fetch":
		return runRepoFetch(ctx, env, args)
	case "repo.recent_commits":
		return runRepoRecentCommits(ctx, env, args)
	case "repo.open_pane":
		return runRepoOpenPane(ctx, env, args)
	case "repo.create_worktree":
		return runRepoCreateWorktree(ctx, env, args)
	case "worktree.cleanup_clean_merged":
		return runWorktreeCleanupCleanMerged(ctx, env, args)
	case "worktree.commits_ahead":
		return runWorktreeCommitsAhead(ctx, env, args)
	case "worktree.push":
		return runWorktreePush(ctx, env, args)
	case "worktree.update_from_main":
		return runWorktreeUpdateFromMain(ctx, env, args)
	case "worktree.merge_to_main":
		return runWorktreeMergeToMain(ctx, env, args)
	case "worktree.open_pane":
		return runWorktreeOpenPane(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown git tailor action %q", actionID)
	}
}

func loadRecordDir(ctx context.Context, env tailorkit.Env, action, kind string, args map[string]any) (domain.Record, string, error) {
	id, err := tailorkit.ReqArg(action, args, "id")
	if err != nil {
		return domain.Record{}, "", err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: kind, ID: id})
	if err != nil {
		return domain.Record{}, "", err
	}
	dir := domain.ResolveCwd(rec.StringProp("path"))
	if dir == "" {
		return rec, "", fmt.Errorf("%s %q has no path", kind, rec.Title())
	}
	return rec, dir, nil
}

func runGit(ctx context.Context, dir string, gitArgs ...string) (string, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "git", append([]string{"-C", dir}, gitArgs...)...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			return text, fmt.Errorf("git %s: %s (%w)", strings.Join(gitArgs, " "), text, err)
		}
		return "", fmt.Errorf("git %s: %w", strings.Join(gitArgs, " "), err)
	}
	return text, nil
}

func remoteToWebURL(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "git@") {
		if host, path, ok := strings.Cut(strings.TrimPrefix(u, "git@"), ":"); ok {
			u = "https://" + host + "/" + strings.TrimPrefix(path, "/")
		}
	} else if strings.HasPrefix(u, "ssh://") {
		rest := strings.TrimPrefix(u, "ssh://")
		if _, afterAt, ok := strings.Cut(rest, "@"); ok {
			rest = afterAt
		}
		u = "https://" + rest
	}
	u = strings.TrimSuffix(u, ".git")
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	return ""
}

func parseCommitLog(raw string) ([]map[string]any, [][]string) {
	cells := [][]string{{"HASH", "DATE", "AUTHOR", "SUBJECT"}}
	var commits []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 4)
		for len(parts) < 4 {
			parts = append(parts, "")
		}
		commits = append(commits, map[string]any{"hash": parts[0], "author": parts[1], "date": parts[2], "subject": parts[3]})
		cells = append(cells, []string{parts[0], parts[2], parts[1], tailorkit.CompactPreview(parts[3], 72)})
	}
	return commits, cells
}

func spawnPaneInDir(ctx context.Context, env tailorkit.Env, rec domain.Record, dir, defaultTitle string, args map[string]any) (tailorkit.Outcome, error) {
	spawnArgs := map[string]any{"cwd": dir, "title": cmp.Or(tailorkit.StrArg(args, "title"), defaultTitle)}
	if prompt := tailorkit.StrArg(args, "prompt"); prompt != "" {
		spawnArgs["prompt"] = prompt
	}
	if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
		spawnArgs["taskId"] = tid
	}
	if env.RecordProjects != nil {
		if pids := env.RecordProjects(ctx, rec.Ref()); len(pids) > 0 {
			spawnArgs["projectId"] = pids[0]
		}
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	return env.Execute(ctx, "pane.spawn", spawnArgs)
}

func runRepoOpenGitHub(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("repo.open_github", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	repo, err := env.Store.Get(ctx, domain.Ref{Kind: "repo", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rawRemote := strings.TrimSpace(repo.StringProp("remote"))
	if rawRemote == "" && domain.Env("NO_EXEC") != "1" {
		if dir := domain.ResolveCwd(repo.StringProp("path")); dir != "" {
			rawRemote, _ = runGit(ctx, dir, "remote", "get-url", cmp.Or(tailorkit.StrArg(args, "remote"), "origin"))
		}
	}
	webURL := remoteToWebURL(rawRemote)
	if webURL == "" {
		return tailorkit.Outcome{}, fmt.Errorf("repo %q has no web-openable git remote (%q)", repo.Title(), rawRemote)
	}
	if env.OpenExternal != nil {
		env.OpenExternal(webURL)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Opened %s -> %s", repo.Title(), webURL),
		Done:    map[string]any{"repoId": id, "remote": rawRemote, "url": webURL},
	}, nil
}

func runRepoFetch(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	repo, dir, err := loadRecordDir(ctx, env, "repo.fetch", "repo", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	prune := tailorkit.BoolArg(args, "prune", true)
	out := "[MABUCHII_NO_EXEC=1] skipped git fetch"
	if domain.Env("NO_EXEC") != "1" {
		gitArgs := []string{"fetch", "--all"}
		if prune {
			gitArgs = append(gitArgs, "--prune")
		}
		if out, err = runGit(ctx, dir, gitArgs...); err != nil {
			return tailorkit.Outcome{}, err
		}
	}
	var syncRes any
	if env.Execute != nil && domain.Env("NO_EXEC") != "1" {
		if sr, serr := env.Execute(ctx, "repo.sync", map[string]any{"id": repo.ID}); serr == nil {
			syncRes = sr.Done
		}
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Fetched %s (%s)", repo.Title(), domain.ShortCwd(dir)),
		Done:    map[string]any{"repoId": repo.ID, "path": dir, "prune": prune, "output": out, "synced": syncRes},
	}, nil
}

func runRepoRecentCommits(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	repo, dir, err := loadRecordDir(ctx, env, "repo.recent_commits", "repo", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	limit := max(1, tailorkit.IntArg(args, "limit", 20))
	branch := tailorkit.StrArg(args, "branch")
	raw := ""
	if domain.Env("NO_EXEC") != "1" {
		gitArgs := []string{"log", fmt.Sprintf("-n%d", limit), "--pretty=format:%h%x1f%an%x1f%ad%x1f%s", "--date=short"}
		if branch != "" {
			gitArgs = append(gitArgs, branch)
		}
		if raw, err = runGit(ctx, dir, gitArgs...); err != nil {
			return tailorkit.Outcome{}, err
		}
	}
	commits, cells := parseCommitLog(raw)
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%d recent commit(s) in %s", len(commits), repo.Title()),
		Data:    tailorkit.Listing{Fields: map[string]any{"repoId": repo.ID, "branch": branch, "count": len(commits), "commits": commits}, Cells: cells},
	}, nil
}

func runRepoOpenPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	repo, dir, err := loadRecordDir(ctx, env, "repo.open_pane", "repo", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	res, err := spawnPaneInDir(ctx, env, repo, dir, repo.Title(), args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "references", repo.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Opened pane in %s (%s)", repo.Title(), domain.ShortCwd(dir)),
		Done:    res.Done, UIEffect: "focus_agents", Warnings: res.Warnings,
	}, nil
}

func runRepoCreateWorktree(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	repo, repoDir, err := loadRecordDir(ctx, env, "repo.create_worktree", "repo", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	branch, err := tailorkit.ReqArg("repo.create_worktree", args, "branch")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	wtPath := domain.ResolveCwd(tailorkit.StrArg(args, "path"))
	if wtPath == "" {
		wtPath = filepath.Join(filepath.Dir(filepath.Clean(repoDir)), ".wt-"+cmp.Or(tailorkit.Slugify(branch, 40), "worktree"))
	}
	if env.CreateWorktree == nil {
		return tailorkit.Outcome{}, errors.New("worktree creation backend not available")
	}
	created, err := env.CreateWorktree(ctx, repoDir, wtPath, branch)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	regArgs := map[string]any{"path": created.Path, "branch": created.Branch}
	if taskID := tailorkit.StrArg(args, "taskId"); taskID != "" {
		regArgs["taskId"] = taskID
	}
	regRes, err := env.Execute(ctx, "worktree.register", regArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Created worktree %s (%s) in %s", domain.ShortCwd(created.Path), created.Branch, repo.Title()),
		Done:    map[string]any{"repoId": repo.ID, "path": created.Path, "branch": created.Branch, "beginSays": created.BeginSays, "registered": regRes.Done},
	}, nil
}

func resolveWorktreeBase(ctx context.Context, env tailorkit.Env, wt domain.Record, explicit string) string {
	if b := cmp.Or(strings.TrimSpace(explicit), strings.TrimSpace(wt.StringProp("baseBranch"))); b != "" {
		return b
	}
	if rid := strings.TrimSpace(wt.StringProp("repoId")); rid != "" {
		if repo, err := env.Store.Get(ctx, domain.Ref{Kind: "repo", ID: rid}); err == nil {
			if b := strings.TrimSpace(repo.StringProp("defaultBranch")); b != "" {
				return b
			}
		}
	}
	return "main"
}

func runWorktreeCleanupCleanMerged(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun, repoFilter := tailorkit.BoolArg(args, "dryRun", false), tailorkit.StrArg(args, "repoId")
	wts, err := env.Store.List(ctx, domain.Query{Kind: "worktree", Limit: 1000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	liveCwds := map[string]bool{}
	if env.Mux != nil {
		for _, p := range env.Mux.List() {
			if p.Alive && p.Cwd != "" {
				liveCwds[filepath.Clean(domain.ResolveCwd(p.Cwd))] = true
			}
		}
	}
	var removed, skipped []string
	for _, wt := range wts {
		if wt.BoolProp("archived") || wt.BoolProp("mainCheckout") || !wt.BoolProp("merged") || wt.BoolProp("dirty") {
			continue
		}
		if repoFilter != "" && wt.StringProp("repoId") != repoFilter {
			continue
		}
		p := filepath.Clean(domain.ResolveCwd(wt.StringProp("path")))
		if p != "" && liveCwds[p] {
			skipped = append(skipped, wt.ID+": open pane in folder")
			continue
		}
		if p != "" && domain.Env("NO_EXEC") != "1" {
			if _, serr := os.Stat(p); serr == nil {
				if st, gerr := runGit(ctx, p, "status", "--porcelain"); gerr != nil || strings.TrimSpace(st) != "" {
					skipped = append(skipped, wt.ID+": uncommitted changes")
					continue
				}
			}
		}
		if !dryRun {
			if _, cerr := env.Execute(ctx, "worktree.cleanup", map[string]any{"id": wt.ID}); cerr != nil {
				skipped = append(skipped, wt.ID+": "+cerr.Error())
				continue
			}
		}
		removed = append(removed, wt.ID)
	}
	verb := "Cleaned up"
	if dryRun {
		verb = "Would clean up"
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("%s %d clean merged worktree(s) (%d skipped)", verb, len(removed), len(skipped)),
		Done:     map[string]any{"removed": removed, "skipped": skipped, "dryRun": dryRun},
		Warnings: skipped,
	}, nil
}

func runWorktreeCommitsAhead(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	wt, dir, err := loadRecordDir(ctx, env, "worktree.commits_ahead", "worktree", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	base, limit := resolveWorktreeBase(ctx, env, wt, tailorkit.StrArg(args, "base")), max(1, tailorkit.IntArg(args, "limit", 50))
	raw := ""
	if domain.Env("NO_EXEC") != "1" {
		raw, err = runGit(ctx, dir, "log", base+"..HEAD", fmt.Sprintf("-n%d", limit), "--pretty=format:%h%x1f%an%x1f%ad%x1f%s", "--date=short")
		if err != nil {
			if raw, err = runGit(ctx, dir, "log", "origin/"+base+"..HEAD", fmt.Sprintf("-n%d", limit), "--pretty=format:%h%x1f%an%x1f%ad%x1f%s", "--date=short"); err != nil {
				return tailorkit.Outcome{}, err
			}
		}
	}
	commits, cells := parseCommitLog(raw)
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%d commit(s) ahead of %s on %s", len(commits), base, cmp.Or(wt.StringProp("branch"), wt.Title())),
		Data:    tailorkit.Listing{Fields: map[string]any{"worktreeId": wt.ID, "branch": wt.StringProp("branch"), "base": base, "count": len(commits), "commits": commits}, Cells: cells},
	}, nil
}

func runWorktreePush(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	wt, dir, err := loadRecordDir(ctx, env, "worktree.push", "worktree", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	remote := cmp.Or(tailorkit.StrArg(args, "remote"), "origin")
	out := "[MABUCHII_NO_EXEC=1] skipped git push"
	if domain.Env("NO_EXEC") != "1" {
		gitArgs := []string{"push", "-u", remote, "HEAD"}
		if tailorkit.BoolArg(args, "forceWithLease", false) {
			gitArgs = append(gitArgs, "--force-with-lease")
		}
		if out, err = runGit(ctx, dir, gitArgs...); err != nil {
			return tailorkit.Outcome{}, err
		}
		_, _ = env.Execute(ctx, "repo.sync", map[string]any{"path": dir})
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Pushed %s to %s", cmp.Or(wt.StringProp("branch"), wt.Title()), remote),
		Done:    map[string]any{"worktreeId": wt.ID, "branch": wt.StringProp("branch"), "remote": remote, "output": out},
	}, nil
}

func runWorktreeUpdateFromMain(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	wt, dir, err := loadRecordDir(ctx, env, "worktree.update_from_main", "worktree", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	base := resolveWorktreeBase(ctx, env, wt, tailorkit.StrArg(args, "base"))
	strategy := cmp.Or(strings.ToLower(tailorkit.StrArg(args, "strategy")), "merge")
	if domain.Env("NO_EXEC") == "1" {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Would %s origin/%s into %s", strategy, base, wt.Title()),
			Done:    map[string]any{"worktreeId": wt.ID, "base": base, "strategy": strategy, "simulated": true},
		}, nil
	}
	_, _ = runGit(ctx, dir, "fetch", "origin", base)
	if strategy == "rebase" {
		out, rerr := runGit(ctx, dir, "rebase", "origin/"+base)
		_, _ = env.Execute(ctx, "repo.sync", map[string]any{"path": dir})
		if rerr != nil {
			return tailorkit.Outcome{}, rerr
		}
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Rebased %s onto origin/%s", cmp.Or(wt.StringProp("branch"), wt.Title()), base),
			Done:    map[string]any{"worktreeId": wt.ID, "base": base, "strategy": strategy, "output": out},
		}, nil
	}
	res, err := env.Execute(ctx, "branch.bring_in", map[string]any{"path": dir, "from": "origin/" + base})
	return tailorkit.Outcome{Message: res.Message, Done: res.Done, Warnings: res.Warnings}, err
}

func runWorktreeMergeToMain(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	wt, dir, err := loadRecordDir(ctx, env, "worktree.merge_to_main", "worktree", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	branch := strings.TrimSpace(wt.StringProp("branch"))
	if branch == "" {
		return tailorkit.Outcome{}, fmt.Errorf("worktree %q has no branch", wt.Title())
	}
	base, checkOnly := resolveWorktreeBase(ctx, env, wt, tailorkit.StrArg(args, "base")), tailorkit.BoolArg(args, "checkOnly", false)
	if domain.Env("NO_EXEC") == "1" {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Would merge %s into %s", branch, base),
			Done:    map[string]any{"worktreeId": wt.ID, "branch": branch, "base": base, "checkOnly": checkOnly, "simulated": true},
		}, nil
	}
	clashRes, err := env.Execute(ctx, "branch.check_clash", map[string]any{"path": dir, "base": base, "branches": []string{branch}})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if m, ok := clashRes.Data.(map[string]any); ok && domain.FormatValue(m["answer"]) == "clash" {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Cannot merge %s into %s: %s", branch, base, clashRes.Message),
			Done:    map[string]any{"worktreeId": wt.ID, "branch": branch, "base": base, "merged": false, "clashes": m["clashes"]},
		}, nil
	}
	if checkOnly {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("%s merges cleanly into %s", branch, base),
			Done:    map[string]any{"worktreeId": wt.ID, "branch": branch, "base": base, "clean": true, "checkOnly": true},
		}, nil
	}
	mainDir := dir
	if rid := strings.TrimSpace(wt.StringProp("repoId")); rid != "" {
		if repo, rerr := env.Store.Get(ctx, domain.Ref{Kind: "repo", ID: rid}); rerr == nil && repo.StringProp("path") != "" {
			mainDir = domain.ResolveCwd(repo.StringProp("path"))
		}
	}
	if st, serr := runGit(ctx, mainDir, "status", "--porcelain"); serr == nil && strings.TrimSpace(st) != "" {
		return tailorkit.Outcome{}, fmt.Errorf("main checkout %s has uncommitted changes; commit or stash first", domain.ShortCwd(mainDir))
	}
	if cur, _ := runGit(ctx, mainDir, "rev-parse", "--abbrev-ref", "HEAD"); cur != base {
		return tailorkit.Outcome{}, fmt.Errorf("main checkout %s is on %q, expected %q", domain.ShortCwd(mainDir), cur, base)
	}
	out, merr := runGit(ctx, mainDir, "merge", "--no-ff", branch)
	if merr != nil {
		_, _ = runGit(ctx, mainDir, "merge", "--abort")
		return tailorkit.Outcome{}, merr
	}
	_, _ = env.Execute(ctx, "repo.sync", map[string]any{"path": mainDir})
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Merged %s into %s", branch, base),
		Done:    map[string]any{"worktreeId": wt.ID, "branch": branch, "base": base, "merged": true, "output": out},
	}, nil
}

func runWorktreeOpenPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	wt, dir, err := loadRecordDir(ctx, env, "worktree.open_pane", "worktree", args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	res, err := spawnPaneInDir(ctx, env, wt, dir, cmp.Or(wt.StringProp("branch"), wt.Title()), args)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Execute(ctx, "worktree.link", map[string]any{"id": wt.ID, "paneId": paneRec.ID})
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Opened pane in worktree %s (%s)", cmp.Or(wt.StringProp("branch"), wt.ID), domain.ShortCwd(dir)),
		Done:    res.Done, UIEffect: "focus_agents", Warnings: res.Warnings,
	}, nil
}
