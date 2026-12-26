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
	case "worktree.link", "worktree.unlink":
		return d.linkWorktree(ctx, actionID, args)
	case "repo.sync":
		return d.syncRepos(ctx, actionID, args)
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
		Done:     map[string]any{"path": reg[0], "runId": runID, "taskId": taskID},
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
		Done:     prRec,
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
			Done:     updated,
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
					return Result{ActionID: actionID, Done: failed}, fmt.Errorf("CI failed on %s:\n%s", prTarget, strings.Join(failed, "\n"))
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
		Done:     updated,
	}, nil
}

func shortIDHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}
