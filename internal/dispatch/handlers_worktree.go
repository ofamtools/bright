package dispatch

import (
	"cmp"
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
	"bright/internal/gittrack"
	"bright/internal/gitwork"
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
	case "worktree.cleanup_merged":
		return d.cleanupMerged(ctx, actionID, args)
	case "worktree.link", "worktree.unlink":
		return d.linkWorktree(ctx, actionID, args)
	case "repo.sync":
		return d.syncRepos(ctx, actionID, args)
	case "repo.move_on":
		return d.moveOn(ctx, actionID, args)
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
	runID := d.runOfCaller(ctx, args)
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
	runID := d.runOfCaller(ctx, args)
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
	cwd = resolveGHDir(cwd, d.settingText(ctx, domain.GHCwdSetting))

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
		cmd, ghBin, err := d.ghCommand(ctx, cwd, ghArgs...)
		if err != nil {
			return Result{}, fmt.Errorf("gh pr create failed: %w", err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			return Result{}, fmt.Errorf("gh pr create failed (bin=%s, dir=%s): %s (%w)", ghBin, cmd.Dir, strings.TrimSpace(string(out)), err)
		}
		prURL = strings.TrimSpace(string(out))
	}

	status := "open"
	if draft {
		status = "draft"
	}
	paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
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
	if paneID != "" {
		prProps["paneId"] = paneID
	}
	prRec, err := d.store.Create(ctx, "pr", "", prProps)
	if err != nil {
		return Result{}, err
	}
	if paneID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", prRec.Ref(), nil)
		d.relatePaneArtifact(ctx, paneID, prRec.Ref())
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
	runID := d.runOfCaller(ctx, args)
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
	cwd := d.resolvePRCwd(ctx, strArg(args, "cwd"), prRec, false)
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
	lastCheckErr := ""
	for {
		cmd, ghBin, err := d.ghCommand(ctx, cwd, "pr", "checks", prTarget, "--json", "name,state,bucket,link")
		if err != nil {
			return Result{}, fmt.Errorf("gh pr checks failed: %w", err)
		}
		out, err := cmd.Output()
		if err == nil {
			lastCheckErr = ""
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
		} else {
			detail := err.Error()
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
				detail = strings.TrimSpace(string(exitErr.Stderr))
			}
			lastCheckErr = fmt.Sprintf("bin=%s, dir=%s: %s", ghBin, cmd.Dir, detail)
		}
		if time.Now().After(deadline) {
			if lastCheckErr != "" {
				return Result{}, fmt.Errorf("timed out waiting for CI on %s after %ds (last gh error: %s)", prTarget, timeoutSec, lastCheckErr)
			}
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
		readyCmd, ghBin, err := d.ghCommand(ctx, cwd, "pr", "ready", prTarget)
		if err != nil {
			return Result{}, fmt.Errorf("gh pr ready failed: %w", err)
		}
		if out, err := readyCmd.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("gh pr ready failed (bin=%s, dir=%s): %s (%w)", ghBin, readyCmd.Dir, strings.TrimSpace(string(out)), err)
		}
		patch["draft"] = false
		patch["status"] = "open"
	}
	if reviewers != "" {
		revCmd, ghBin, err := d.ghCommand(ctx, cwd, "pr", "edit", prTarget, "--add-reviewer", reviewers)
		if err != nil {
			return Result{}, fmt.Errorf("gh pr edit --add-reviewer failed: %w", err)
		}
		if out, err := revCmd.CombinedOutput(); err != nil {
			return Result{}, fmt.Errorf("gh pr edit --add-reviewer failed (bin=%s, dir=%s): %s (%w)", ghBin, revCmd.Dir, strings.TrimSpace(string(out)), err)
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

// stayed is a branch that is still there, and why.
type stayed struct {
	Branch string `json:"branch"`
	Why    string `json:"why"`
}

// cleanupMerged removes the named branches after they went out: the folder, the branch here, and
// the one on the remote. What stays is no failure: the answer says why, and the next call goes on.
func (d *Dispatcher) cleanupMerged(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	branches, err := atCommits(args)
	if err != nil {
		return Result{}, err
	}
	w, err := d.branchWork(ctx, args)
	if err != nil {
		return Result{}, err
	}
	list, err := w.repo().Leavings(ctx, branches)
	if err != nil {
		return Result{}, err
	}
	known, err := d.git.Sync(ctx, gittrack.Request{Dir: w.folder(), Force: true})
	if err != nil {
		return Result{}, err
	}
	removed, gone, stays, notes := []string{}, []string{}, []stayed{}, []string{}
	for _, l := range list {
		switch note, why := d.letGo(ctx, w, known, l); {
		case why != "":
			stays = append(stays, stayed{l.Name, why})
		case l.Here == "" && l.There == "":
			gone = append(gone, l.Name)
		default:
			removed = append(removed, l.Name)
			if note != "" {
				notes = append(notes, note)
			}
		}
	}
	if folder := domain.ResolveCwd(strArg(args, "folder")); folder != "" {
		note, why, err := d.letMergeFolderGo(ctx, w, known, folder, d.claimOf(args))
		if err != nil {
			why = err.Error()
		}
		if why != "" {
			stays = append(stays, stayed{folder, why})
		} else if note != "" {
			notes = append(notes, note)
		}
	}
	d.lookAgain(ctx, w.folder())
	var text []string
	if len(removed) > 0 {
		text = append(text, "Removed: "+strings.Join(removed, ", "))
	}
	if len(gone) > 0 {
		text = append(text, "Gone before: "+strings.Join(gone, ", "))
	}
	for _, s := range stays {
		text = append(text, s.Branch+" stays: "+s.Why)
	}
	return Result{
		ActionID: actionID, Message: strings.Join(text, ". "), Warnings: notes,
		Done: map[string]any{"removed": removed, "gone": gone, "stayed": stays, "notes": notes},
	}, nil
}

// letGo removes one branch wherever it is. The one on the remote is last: while something of it is
// here, it is there too.
func (d *Dispatcher) letGo(ctx context.Context, w branchWork, known gittrack.Synced, l gitwork.Leaving) (note, why string) {
	switch {
	case l.Stays != "":
		return "", l.Stays
	case l.Main:
		return "", "it is checked out in the main folder of the repo, " + domain.ShortCwd(l.Folder)
	case l.Folder != "":
		if note, why = d.letFolderGo(ctx, w, known, l.Folder, l.Name); why != "" {
			return "", why
		}
	}
	if l.Here != "" {
		if err := w.repo().DropBranch(ctx, l.Name, l.Here); err != nil {
			return "", err.Error()
		}
	}
	if l.StaysThere != "" {
		return "", "only on the remote: " + l.StaysThere
	}
	if l.There != "" {
		if err := w.repo().DropPushed(ctx, l.Name, l.There); err != nil {
			return "", "only on the remote: " + err.Error()
		}
	}
	return note, ""
}

// letMergeFolderGo removes a folder of branch.merge_set, when no other run has it.
func (d *Dispatcher) letMergeFolderGo(ctx context.Context, w branchWork, known gittrack.Synced, folder string, claim gitwork.Claim) (note, why string, err error) {
	own, gone, err := w.repo().LetGo(ctx, folder, claim, func() error {
		note, why = d.letFolderGo(ctx, w, known, folder, "")
		return nil
	})
	if err == nil && !own && !gone {
		why = "Bright did not make it for branches that go out together"
	}
	return note, why, err
}

// letFolderGo removes a folder with its branch, by the rules of worktree.cleanup, and not while a
// pane is open in it.
func (d *Dispatcher) letFolderGo(ctx context.Context, w branchWork, known gittrack.Synced, folder, branch string) (note, why string) {
	panes, err := d.panesAt(ctx, w.records(), folder)
	if err != nil {
		return "", err.Error()
	}
	if len(panes) > 0 {
		return "", paneTitles(panes) + " is still open in its folder. Call this again when it is closed"
	}
	rec, ok := known.At(folder)
	if !ok || rec.StringProp("branch") != branch {
		return "", "Bright has no true record of its folder " + domain.ShortCwd(folder)
	}
	msg, err := pipeline.CleanupMergedWorktree(ctx, d.store, rec.ID)
	if err != nil {
		return "", err.Error()
	}
	return msg, ""
}
