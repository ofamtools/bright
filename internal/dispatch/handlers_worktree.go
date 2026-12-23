package dispatch

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/pipeline"
)

func (d *Dispatcher) dispatchWorktreeAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "worktree.register":
		return d.handleWorktreeRegister(ctx, actionID, args)
	case "worktree.cleanup":
		id := strArg(args, "id")
		force := boolArg(args, "force", false)
		msg, err := pipeline.CleanupWorktreeNow(ctx, d.store, id, force)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: msg}, nil
	case "pipeline.report_artifact":
		return d.handleReportArtifact(ctx, actionID, args)
	case "pr.create":
		return d.handlePRCreate(ctx, actionID, args)
	case "pr.babysit":
		return d.handlePRBabysit(ctx, actionID, args)
	default:
		return Result{}, fmt.Errorf("unknown worktree/pr action %q", actionID)
	}
}

func (d *Dispatcher) handleWorktreeRegister(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	wtPath := domain.ResolveCwd(strArg(args, "path"))
	branch := strings.TrimSpace(strArg(args, "branch"))
	if wtPath == "" || branch == "" {
		return Result{}, errors.New("path and branch are required")
	}
	if abs, err := filepath.Abs(wtPath); err == nil {
		wtPath = abs
	}

	repoPath := domain.ResolveCwd(strArg(args, "repoPath"))
	remoteURL := ""
	baseBranch := strings.TrimSpace(strArg(args, "baseBranch"))
	if baseBranch == "" {
		baseBranch = "main"
	}

	// Auto-detect primary repo root & remote from git if repoPath not explicitly provided.
	if repoPath == "" {
		if out, err := exec.CommandContext(ctx, "git", "-C", wtPath, "rev-parse", "--git-common-dir").Output(); err == nil {
			common := strings.TrimSpace(string(out))
			if common != "" {
				if !filepath.IsAbs(common) {
					common = filepath.Join(wtPath, common)
				}
				repoPath = filepath.Dir(filepath.Clean(common))
			}
		}
		if repoPath == "" {
			repoPath = wtPath
		}
	}
	if abs, err := filepath.Abs(repoPath); err == nil {
		repoPath = abs
	}
	if out, err := exec.CommandContext(ctx, "git", "-C", repoPath, "remote", "get-url", "origin").Output(); err == nil {
		remoteURL = strings.TrimSpace(string(out))
	}

	runID := strArg(args, "runId")
	if runID == "" {
		runID = strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID"))
	}
	taskID := strArg(args, "taskId")
	if taskID == "" {
		taskID = strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID"))
	}
	autoDelete := boolArg(args, "autoDelete", true)

	// 1. Upsert first-class `repo` record.
	repoID := "repo-" + shortIDHash(repoPath)
	repoTitle := filepath.Base(repoPath)
	repoRec, err := d.store.Upsert(ctx, "repo", repoID, map[string]any{
		"title":         repoTitle,
		"path":          repoPath,
		"remote":        remoteURL,
		"defaultBranch": baseBranch,
		"status":        "active",
	})
	if err != nil {
		return Result{}, err
	}

	// 2. Upsert first-class `worktree` record connected to repo, run, and task.
	wtID := "wt-" + shortIDHash(wtPath)
	wtProps := map[string]any{
		"title":      fmt.Sprintf("%s (%s)", repoTitle, branch),
		"repoId":     repoRec.ID,
		"path":       wtPath,
		"branch":     branch,
		"baseBranch": baseBranch,
		"status":     "active",
		"autoDelete": autoDelete,
	}
	if runID != "" {
		wtProps["runId"] = runID
	}
	if taskID != "" {
		wtProps["taskId"] = taskID
	}
	wtRec, err := d.store.Upsert(ctx, "worktree", wtID, wtProps)
	if err != nil {
		return Result{}, err
	}
	d.applyInheritedProjects(ctx, repoRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "run", ID: runID})
	d.applyInheritedProjects(ctx, wtRec, nil, domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "run", ID: runID}, repoRec.Ref())

	// 3. Patch active pipeline run so all subsequent stages switch cwd -> worktreePath
	// and automatically attach their artifacts to this worktree + repo!
	if runID != "" {
		runRef := domain.Ref{Kind: "run", ID: runID}
		if runRec, rerr := d.store.Get(ctx, runRef); rerr == nil {
			if taskID == "" {
				taskID = runRec.StringProp("taskId")
				if taskID != "" {
					_, _ = d.store.SetProperty(ctx, wtRec.Ref(), "taskId", taskID)
				}
			}
			_, _ = d.store.Patch(ctx, runRef, map[string]any{
				"repoId":       repoRec.ID,
				"worktreeId":   wtRec.ID,
				"worktreePath": wtPath,
				"branch":       branch,
			})
			// Retroactively link any document artifacts already produced in this run to the worktree & repo.
			docs, _ := d.store.List(ctx, domain.Query{Kind: "document", Filters: map[string]string{"runId": runID}})
			for _, doc := range docs {
				_, _ = d.store.Patch(ctx, doc.Ref(), map[string]any{
					"worktreeId": wtRec.ID,
					"repoId":     repoRec.ID,
				})
				_, _ = d.store.Relate(ctx, wtRec.Ref(), "has_artifact", doc.Ref(), nil)
				_, _ = d.store.Relate(ctx, repoRec.Ref(), "has_artifact", doc.Ref(), nil)
			}
		}
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Registered worktree %s (%s -> %s)", wtRec.ID, branch, wtPath),
		Data:     map[string]any{"worktree": wtRec, "repo": repoRec},
	}, nil
}

func (d *Dispatcher) handleReportArtifact(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path := strings.TrimSpace(strArg(args, "path"))
	if path == "" {
		return Result{}, errors.New("path is required")
	}
	runID := strArg(args, "runId")
	if runID == "" {
		runID = strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID"))
	}
	stepID := strArg(args, "stepId")
	if stepID == "" {
		stepID = strings.TrimSpace(os.Getenv("BRIGHT_STEP_ID"))
	}
	paneID := strArg(args, "paneId")
	if paneID == "" {
		paneID = strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID"))
	}
	taskID := strArg(args, "taskId")
	if taskID == "" {
		taskID = strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID"))
	}
	reg := pipeline.RegisterArtifacts(ctx, d.store, runID, taskID, paneID, stepID, []string{path})
	if len(reg) == 0 {
		return Result{}, fmt.Errorf("failed to register artifact %q", path)
	}
	if customTitle := strings.TrimSpace(strArg(args, "title")); customTitle != "" {
		docID := "doc-" + shortIDHash(reg[0])
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "document", ID: docID}, "title", customTitle)
	}
	if docRec, derr := d.store.Get(ctx, domain.Ref{Kind: "document", ID: "doc-" + shortIDHash(reg[0])}); derr == nil {
		d.applyInheritedProjects(ctx, docRec, nil,
			domain.Ref{Kind: "task", ID: taskID},
			domain.Ref{Kind: "pane", ID: paneID},
			domain.Ref{Kind: "run", ID: runID},
		)
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Registered artifact %s", reg[0]),
		Data:     map[string]any{"path": reg[0], "runId": runID, "taskId": taskID},
	}, nil
}

func (d *Dispatcher) handlePRCreate(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	runID := strArg(args, "runId")
	if runID == "" {
		runID = strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID"))
	}
	taskID := strArg(args, "taskId")
	if taskID == "" {
		taskID = strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID"))
	}
	cwd := strArg(args, "cwd")
	worktreeID := ""
	repoID := ""
	branch := ""

	if runID != "" {
		if runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID}); err == nil {
			if cwd == "" {
				cwd = runRec.StringProp("worktreePath")
			}
			if taskID == "" {
				taskID = runRec.StringProp("taskId")
			}
			worktreeID = runRec.StringProp("worktreeId")
			repoID = runRec.StringProp("repoId")
			branch = runRec.StringProp("branch")
		}
	}
	if cwd == "" {
		cwd = strings.TrimSpace(os.Getenv("BRIGHT_WORKTREE_PATH"))
	}
	if cwd == "" && taskID != "" {
		if tk, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			cwd = tk.StringProp("cwd")
		}
	}
	cwd = domain.ResolveCwd(cwd)
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	title := strings.TrimSpace(strArg(args, "title"))
	if title == "" && taskID != "" {
		if tk, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			title = tk.Title()
		}
	}
	if title == "" {
		title = "Pipeline PR"
	}
	body := strArg(args, "body")
	if body == "" {
		body = fmt.Sprintf("Created by bright pipeline run %s.", runID)
	}
	base := strArg(args, "base")
	if base == "" {
		base = "main"
	}
	draft := boolArg(args, "draft", true)

	if branch == "" {
		if out, err := exec.CommandContext(ctx, "git", "-C", cwd, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
			branch = strings.TrimSpace(string(out))
		}
	}

	// Ensure branch is pushed before opening PR (skip in BRIGHT_NO_EXEC test mode).
	prURL := ""
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		prURL = fmt.Sprintf("https://github.com/local/%s/pull/draft", branch)
	} else {
		if out, err := exec.CommandContext(ctx, "git", "-C", cwd, "push", "-u", "origin", "HEAD").CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("git push failed: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		ghArgs := []string{"pr", "create", "--title", title, "--body", body, "--base", base}
		if draft {
			ghArgs = append(ghArgs, "--draft")
		}
		cmd := exec.CommandContext(ctx, "gh", ghArgs...)
		cmd.Dir = cwd
		out, err := cmd.CombinedOutput()
		if err != nil {
			return Result{}, fmt.Errorf("gh pr create failed: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		prURL = strings.TrimSpace(string(out))
	}

	status := "open"
	if draft {
		status = "draft"
	}
	prProps := map[string]any{
		"title":      title,
		"url":        prURL,
		"branch":     branch,
		"base":       base,
		"draft":      draft,
		"status":     status,
		"checks":     "pending",
		"cwd":        cwd,
		"taskId":     taskID,
		"runId":      runID,
		"worktreeId": worktreeID,
		"repoId":     repoID,
	}
	prRec, err := d.store.Create(ctx, "pr", "", prProps)
	if err != nil {
		return Result{}, err
	}
	if runID != "" {
		_, _ = d.store.Patch(ctx, domain.Ref{Kind: "run", ID: runID}, map[string]any{
			"prId":  prRec.ID,
			"prUrl": prURL,
		})
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "run", ID: runID}, "produced", prRec.Ref(), nil)
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Created %s PR %s (%s)", status, prRec.ID, prURL),
		Data:     prRec,
	}, nil
}

func (d *Dispatcher) handlePRBabysit(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	prID := strArg(args, "id")
	runID := strArg(args, "runId")
	if runID == "" {
		runID = strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID"))
	}
	if prID == "" && runID != "" {
		if runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: runID}); err == nil {
			prID = runRec.StringProp("prId")
		}
	}
	if prID == "" {
		return Result{}, errors.New("pr id or runId with prId is required")
	}
	prRec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: prID})
	if err != nil {
		return Result{}, err
	}
	cwd := domain.ResolveCwd(prRec.StringProp("cwd"))
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	prTarget := prRec.StringProp("url")
	if prTarget == "" {
		prTarget = prRec.StringProp("branch")
	}
	readyOnGreen := boolArg(args, "readyOnGreen", true)
	reviewers := strings.TrimSpace(strArg(args, "reviewers"))
	pollSec := intArg(args, "pollSeconds")
	if pollSec <= 0 {
		pollSec = 15
	}
	timeoutSec := intArg(args, "timeoutSeconds")
	if timeoutSec <= 0 {
		timeoutSec = 900
	}

	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		patch := map[string]any{"checks": "passing"}
		if readyOnGreen && prRec.BoolProp("draft") {
			patch["draft"] = false
			patch["status"] = "open"
		}
		if reviewers != "" {
			patch["reviewers"] = reviewers
		}
		updated, _ := d.store.Patch(ctx, prRec.Ref(), patch)
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("PR %s CI green (ready=%v reviewers=%q)", prRec.ID, readyOnGreen, reviewers),
			Data:     updated,
		}, nil
	}

	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	type ghCheck struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		Bucket string `json:"bucket"`
		Link   string `json:"link"`
	}
	for {
		cmd := exec.CommandContext(ctx, "gh", "pr", "checks", prTarget, "--json", "name,state,bucket,link")
		cmd.Dir = cwd
		out, err := cmd.Output()
		if err == nil {
			var checks []ghCheck
			if jerr := json.Unmarshal(out, &checks); jerr == nil && len(checks) > 0 {
				pending, failed := 0, []string(nil)
				for _, c := range checks {
					b := strings.ToLower(c.Bucket)
					switch b {
					case "pass", "skipping":
					case "fail", "cancel":
						failed = append(failed, fmt.Sprintf("%s (%s): %s", c.Name, c.State, c.Link))
					default:
						pending++
					}
				}
				if len(failed) > 0 {
					_, _ = d.store.Patch(ctx, prRec.Ref(), map[string]any{"checks": "failing"})
					return Result{ActionID: actionID, Data: failed}, fmt.Errorf("CI failed on %s:\n%s", prTarget, strings.Join(failed, "\n"))
				}
				if pending == 0 {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			return Result{}, fmt.Errorf("timed out waiting for CI on %s after %ds", prTarget, timeoutSec)
		}
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-time.After(time.Duration(pollSec) * time.Second):
		}
	}

	patch := map[string]any{"checks": "passing"}
	if readyOnGreen && prRec.BoolProp("draft") {
		readyCmd := exec.CommandContext(ctx, "gh", "pr", "ready", prTarget)
		readyCmd.Dir = cwd
		if out, err := readyCmd.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("gh pr ready failed: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		patch["draft"] = false
		patch["status"] = "open"
	}
	if reviewers != "" {
		revCmd := exec.CommandContext(ctx, "gh", "pr", "edit", prTarget, "--add-reviewer", reviewers)
		revCmd.Dir = cwd
		if out, err := revCmd.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("gh pr edit --add-reviewer failed: %s (%w)", strings.TrimSpace(string(out)), err)
		}
		patch["reviewers"] = reviewers
	}
	updated, _ := d.store.Patch(ctx, prRec.Ref(), patch)
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("PR %s CI green — ready=%v reviewers=%q", prTarget, readyOnGreen, reviewers),
		Data:     updated,
	}, nil
}

func shortIDHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}
