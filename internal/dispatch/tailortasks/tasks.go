// Package tailortasks implements tailored task and lane catalog actions.
package tailortasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Run executes one tailored task.* or lane.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "task.split_subtasks":
		return runTaskSplitSubtasks(ctx, env, args)
	case "task.archive_untitled":
		return runTaskArchiveUntitled(ctx, env, args)
	case "task.snooze":
		return runTaskSnooze(ctx, env, args)
	case "task.copy_tree":
		return runTaskCopyTree(ctx, env, args)
	case "task.merge":
		return runTaskMerge(ctx, env, args)
	case "task.create_worktree":
		return runTaskCreateWorktree(ctx, env, args)
	case "lane.complete_tree":
		return runLaneCompleteTree(ctx, env, args)
	case "lane.ask_progress":
		return runLaneAskProgress(ctx, env, args)
	case "lane.start_agent":
		return runLaneStartAgent(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown task/lane tailor action %q", actionID)
	}
}

func runTaskSplitSubtasks(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("task.split_subtasks", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tree, err := env.Store.TaskTree(ctx, id)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	root := tree[0]
	var b strings.Builder
	fmt.Fprintf(&b, "Split task %q (`%s`) into concrete, well-scoped child subtasks.\n", root.Title(), root.ID)
	fmt.Fprintf(&b, "Create each child subtask directly in Bright using `bright task add_subtask --id %s --title \"...\" --body \"...\"` (or MCP `task.add_subtask`).\n", root.ID)
	if body := strings.TrimSpace(root.TaskBody()); body != "" && body != strings.TrimSpace(root.Title()) {
		fmt.Fprintf(&b, "\nTask details:\n%s\n", body)
	}
	if len(tree) > 1 {
		fmt.Fprintf(&b, "\nExisting subtasks:\n%s\n", store.FormatTaskTreePrompt(tree))
	}
	if extra := tailorkit.StrArg(args, "instructions"); extra != "" {
		fmt.Fprintf(&b, "\nAdditional guidance:\n%s\n", extra)
	}
	prompt := strings.TrimSpace(b.String())
	sendArgs := map[string]any{"id": id, "text": prompt}
	if pid := tailorkit.StrArg(args, "paneId"); pid != "" {
		sendArgs["paneId"] = pid
	}
	if h := tailorkit.StrArg(args, "harness"); h != "" {
		sendArgs["harness"] = h
	}
	res, err := env.Execute(ctx, "task.send_prompt", sendArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Asked agent to split %s into subtasks", root.Title()),
		Done:     map[string]any{"taskId": id, "prompt": prompt, "dispatch": res.Done},
		Warnings: res.Warnings,
	}, nil
}

func runTaskArchiveUntitled(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	tasks, err := env.Store.List(ctx, domain.Query{Kind: "task", Limit: 5000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var refs []domain.Ref
	var ids []string
	for _, tk := range tasks {
		if tk.BoolProp("archived") {
			continue
		}
		if strings.TrimSpace(tk.StringProp("title")) == "" {
			refs = append(refs, tk.Ref())
			ids = append(ids, tk.ID)
		}
	}
	if len(refs) == 0 {
		return tailorkit.Outcome{
			Message: "No untitled tasks to archive",
			Done:    map[string]any{"archivedCount": 0, "archivedIds": []string{}, "dryRun": dryRun},
		}, nil
	}
	if dryRun {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Would archive %d untitled task(s)", len(refs)),
			Done:    map[string]any{"archivedCount": len(refs), "archivedIds": ids, "dryRun": true},
		}, nil
	}
	archived, err := env.Store.ArchiveBatch(ctx, refs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Archived %d untitled task(s)", len(archived)),
		Done:    map[string]any{"archivedCount": len(archived), "archivedIds": ids, "dryRun": false},
	}, nil
}

func runTaskSnooze(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("task.snooze", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "task", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	until, err := tailorkit.ParseSnoozeUntil(tailorkit.StrArg(args, "until"), time.Now(), "tomorrow")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dateStr := until.Local().Format("2006-01-02")
	updated, err := env.Store.Patch(ctx, rec.Ref(), map[string]any{
		"snoozedUntil": until.UTC().Format(time.RFC3339),
		"todayDate":    dateStr,
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Snoozed %s until %s", rec.Title(), until.Local().Format("2006-01-02 15:04")),
		Done:    updated,
	}, nil
}

func runTaskCopyTree(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("task.copy_tree", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tree, err := env.Store.TaskTree(ctx, id)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	md := formatTaskTreeMarkdown(tree)
	if env.CopyClipboard != nil {
		env.CopyClipboard(md)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(md, tree[0].Title())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Copied task tree for %s (%d item(s))", tree[0].Title(), len(tree)),
		Data:    map[string]any{"taskId": id, "count": len(tree), "markdown": md},
	}, nil
}

func formatTaskTreeMarkdown(tree []domain.Record) string {
	if len(tree) == 0 {
		return ""
	}
	baseLevel := max(1, tree[0].IntProp("level"))
	var b strings.Builder
	for _, tk := range tree {
		lvl := max(baseLevel, tk.IntProp("level"))
		indent := strings.Repeat("  ", lvl-baseLevel)
		mark := " "
		if strings.EqualFold(tk.StringProp("status"), "done") {
			mark = "x"
		}
		fmt.Fprintf(&b, "%s- [%s] %s\n", indent, mark, tk.Title())
		if body := strings.TrimSpace(tk.StringProp("body")); body != "" && body != strings.TrimSpace(tk.Title()) {
			for _, line := range strings.Split(body, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					fmt.Fprintf(&b, "%s  %s\n", indent, trimmed)
				}
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func runTaskMerge(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	srcID, err := tailorkit.ReqArg("task.merge", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dstID, err := tailorkit.ReqArg("task.merge", args, "targetId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if srcID == dstID {
		return tailorkit.Outcome{}, errors.New("cannot merge a task into itself")
	}
	srcTree, err := env.Store.TaskTree(ctx, srcID)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	for _, node := range srcTree[1:] {
		if node.ID == dstID {
			return tailorkit.Outcome{}, errors.New("cannot merge a task into one of its own subtasks")
		}
	}
	src := srcTree[0]
	dst, err := env.Store.Get(ctx, domain.Ref{Kind: "task", ID: dstID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dstLevel := max(1, dst.IntProp("level"))
	srcLevel := max(1, src.IntProp("level"))
	levelDelta := dstLevel - srcLevel

	// Reparent direct children and adjust descendant levels.
	reparented := 0
	for _, node := range srcTree[1:] {
		patch := map[string]any{}
		if node.StringProp("parentId") == src.ID {
			patch["parentId"] = dst.ID
			reparented++
			_ = env.Store.Unrelate(ctx, node.Ref(), "child_of", src.Ref())
			_, _ = env.Store.Relate(ctx, node.Ref(), "child_of", dst.Ref(), nil)
		}
		if levelDelta != 0 {
			patch["level"] = max(2, node.IntProp("level")+levelDelta)
		}
		if len(patch) > 0 {
			_, _ = env.Store.Patch(ctx, node.Ref(), patch)
		}
	}

	// Move non-self relations from src onto dst.
	movedRels := 0
	if rels, rerr := env.Store.Related(ctx, src.Ref(), ""); rerr == nil {
		for _, rel := range rels {
			other := tailorkit.OtherEnd(rel, src.Ref())
			if other == dst.Ref() || other.IsZero() || rel.Edge == "child_of" {
				continue
			}
			if rel.From == src.Ref() {
				_, _ = env.Store.Relate(ctx, dst.Ref(), rel.Edge, other, rel.Meta)
			} else {
				_, _ = env.Store.Relate(ctx, other, rel.Edge, dst.Ref(), rel.Meta)
			}
			movedRels++
		}
	}

	// Merge body/notes and tags into target.
	mergedPatch := map[string]any{}
	srcSection := strings.TrimSpace(src.TaskBody())
	if srcSection == "" {
		srcSection = src.Title()
	}
	dstBody := strings.TrimSpace(dst.StringProp("body"))
	addition := fmt.Sprintf("Merged from %s (%s):\n%s", src.Title(), src.ID, srcSection)
	if dstBody == "" {
		mergedPatch["body"] = addition
	} else {
		mergedPatch["body"] = dstBody + "\n\n---\n" + addition
	}
	tags := tailorkit.ListArg(dst.Props["tags"])
	for _, t := range tailorkit.ListArg(src.Props["tags"]) {
		if !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	if len(tags) > 0 {
		mergedPatch["tags"] = tags
	}
	updatedDst, err := env.Store.Patch(ctx, dst.Ref(), mergedPatch)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, src.Ref(), "merged_into", dst.Ref(), nil)
	if _, err := env.Store.Archive(ctx, src.Ref()); err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Merged %s into %s (%d subtask(s), %d relation(s))", src.Title(), dst.Title(), reparented, movedRels),
		Done: map[string]any{
			"sourceId":       src.ID,
			"targetId":       dst.ID,
			"reparented":     reparented,
			"movedRelations": movedRels,
			"target":         updatedDst,
		},
	}, nil
}

func runTaskCreateWorktree(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("task.create_worktree", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	task, err := env.Store.Get(ctx, domain.Ref{Kind: "task", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	repoDir := domain.ResolveCwd(cmp.Or(tailorkit.StrArg(args, "repoPath"), task.StringProp("cwd")))
	if repoDir == "" && env.RecordProjects != nil && env.ProjectCwd != nil {
		repoDir = domain.ResolveCwd(env.ProjectCwd(ctx, env.RecordProjects(ctx, task.Ref())))
	}
	if repoDir == "" {
		return tailorkit.Outcome{}, errors.New("no repository directory found on task or project; pass --repo-path")
	}
	slug := cmp.Or(tailorkit.Slugify(task.Title(), 36), tailorkit.Slugify(task.ID, 24), "task")
	branch := cmp.Or(tailorkit.StrArg(args, "branch"), "feat/"+slug)
	wtPath := domain.ResolveCwd(tailorkit.StrArg(args, "path"))
	if wtPath == "" {
		wtPath = filepath.Join(filepath.Dir(filepath.Clean(repoDir)), ".wt-"+slug)
	}
	if env.CreateWorktree == nil {
		return tailorkit.Outcome{}, errors.New("worktree creation backend not available")
	}
	created, err := env.CreateWorktree(ctx, repoDir, wtPath, branch)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	regRes, err := env.Execute(ctx, "worktree.register", map[string]any{
		"path":   created.Path,
		"branch": created.Branch,
		"taskId": task.ID,
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var wtID string
	if m, ok := regRes.Done.(map[string]any); ok {
		if wtRec, ok := m["worktree"].(domain.Record); ok {
			wtID = wtRec.ID
			_, _ = env.Execute(ctx, "worktree.link", map[string]any{"id": wtRec.ID, "taskId": task.ID})
		}
	}
	if strings.TrimSpace(task.StringProp("cwd")) == "" {
		_, _ = env.Store.SetProperty(ctx, task.Ref(), "cwd", created.Path)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Created worktree %s (%s) for %s", domain.ShortCwd(created.Path), created.Branch, task.Title()),
		Done: map[string]any{
			"taskId":     task.ID,
			"worktreeId": wtID,
			"path":       created.Path,
			"branch":     created.Branch,
			"beginSays":  created.BeginSays,
			"registered": regRes.Done,
		},
	}, nil
}
