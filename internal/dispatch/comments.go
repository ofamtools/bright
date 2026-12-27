package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"bright/internal/domain"
)

const (
	edgeCommentOn       = "comment_on"
	edgeReplyTo         = "reply_to"
	edgeDirectComment   = "direct_comment"
	edgeThreadedComment = "threaded_comment"
)

func (d *Dispatcher) dispatchCommentAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "comment.add":
		res, err := d.commentAdd(ctx, args)
		return res, true, err
	case "comment.reply":
		res, err := d.commentReply(ctx, args)
		return res, true, err
	case "comment.mark_read":
		res, err := d.commentMarkRead(ctx, args)
		return res, true, err
	case "comment.list":
		res, err := d.commentList(ctx, args)
		return res, true, err
	default:
		return Result{}, false, nil
	}
}

func (d *Dispatcher) commentAdd(ctx context.Context, args map[string]any) (Result, error) {
	body := strings.TrimSpace(strArg(args, "body"))
	if body == "" {
		return Result{}, fmt.Errorf("comment.add requires --body")
	}
	targetKind := strings.TrimSpace(strArg(args, "targetKind"))
	targetID := strings.TrimSpace(strArg(args, "targetId"))
	taskID := strings.TrimSpace(strArg(args, "taskId"))
	if targetKind == "" && targetID == "" {
		if taskID == "" {
			taskID = strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID"))
		}
		if taskID != "" {
			targetKind = "task"
			targetID = taskID
		}
	} else if targetKind == "" && targetID != "" {
		if k, id, ok := strings.Cut(targetID, ":"); ok && k != "" && id != "" {
			targetKind, targetID = k, id
		} else {
			return Result{}, fmt.Errorf("comment.add requires --target-kind when --target-id is given")
		}
	}
	if targetKind == "" || targetID == "" {
		return Result{}, fmt.Errorf("comment.add requires a target (--target-kind + --target-id, or --task-id)")
	}
	if targetKind == "task" && taskID == "" {
		taskID = targetID
	}

	paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
	projID := cmp.Or(strings.TrimSpace(strArg(args, "projectId")), strings.TrimSpace(os.Getenv("BRIGHT_PROJECT_ID")))
	author := strings.TrimSpace(strArg(args, "author"))
	if author == "" && paneID != "" {
		if pane, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			author = pane.Title()
		}
	}
	if author == "" {
		author = "owner"
	}
	title := strings.TrimSpace(strArg(args, "title"))
	if title == "" {
		first, _, _ := strings.Cut(body, "\n")
		title = domain.CompactTaskTitle(strings.TrimSpace(first))
	}
	unread := boolArg(args, "unread", true)

	scope := "direct"
	if targetKind != "task" {
		scope = "threaded"
	}

	props := map[string]any{
		"title":         title,
		"body":          body,
		"author":        author,
		"targetKind":    targetKind,
		"targetId":      targetID,
		"relationScope": scope,
		"unread":        unread,
	}
	if paneID != "" {
		props["authorPaneId"] = paneID
	}
	if taskID != "" {
		props["taskId"] = taskID
	}
	if projID != "" {
		props["projectId"] = projID
	}

	rec, err := d.store.Create(ctx, "comment", "", props)
	if err != nil {
		return Result{}, err
	}

	targetRef := domain.Ref{Kind: targetKind, ID: targetID}
	_, _ = d.store.Relate(ctx, rec.Ref(), edgeCommentOn, targetRef, nil)

	if targetKind == "task" {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeDirectComment, targetRef, nil)
	} else {
		// Propagate threaded_comment links to every task related to the target record.
		relatedTasks := d.collectRelatedTasksForComment(ctx, targetRef, taskID)
		for _, tid := range relatedTasks {
			_, _ = d.store.Relate(ctx, rec.Ref(), edgeThreadedComment, domain.Ref{Kind: "task", ID: tid}, nil)
		}
		if taskID == "" && len(relatedTasks) > 0 {
			_, _ = d.store.SetProperty(ctx, rec.Ref(), "taskId", relatedTasks[0])
			if fresh, gerr := d.store.Get(ctx, rec.Ref()); gerr == nil {
				rec = fresh
			}
		}
	}

	return Result{
		ActionID: "comment.add",
		Message:  fmt.Sprintf("Added comment %s on %s:%s", rec.ID, targetKind, targetID),
		Done:     rec,
	}, nil
}

func (d *Dispatcher) commentReply(ctx context.Context, args map[string]any) (Result, error) {
	parentID := strings.TrimSpace(strArg(args, "id"))
	body := strings.TrimSpace(strArg(args, "body"))
	if parentID == "" || body == "" {
		return Result{}, fmt.Errorf("comment.reply requires --id and --body")
	}
	parentRef := domain.Ref{Kind: "comment", ID: parentID}
	parent, err := d.store.Get(ctx, parentRef)
	if err != nil {
		return Result{}, err
	}

	targetKind := cmp.Or(strings.TrimSpace(parent.StringProp("targetKind")), "comment")
	targetID := cmp.Or(strings.TrimSpace(parent.StringProp("targetId")), parent.ID)
	taskID := strings.TrimSpace(parent.StringProp("taskId"))
	paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
	author := strings.TrimSpace(strArg(args, "author"))
	if author == "" && paneID != "" {
		if pane, perr := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
			author = pane.Title()
		}
	}
	if author == "" {
		author = "owner"
	}
	first, _, _ := strings.Cut(body, "\n")
	title := domain.CompactTaskTitle(strings.TrimSpace(first))
	unread := boolArg(args, "unread", true)

	props := map[string]any{
		"title":           title,
		"body":            body,
		"author":          author,
		"targetKind":      targetKind,
		"targetId":        targetID,
		"parentCommentId": parent.ID,
		"relationScope":   "threaded",
		"unread":          unread,
	}
	if paneID != "" {
		props["authorPaneId"] = paneID
	}
	if taskID != "" {
		props["taskId"] = taskID
	}
	if pid := strings.TrimSpace(parent.StringProp("projectId")); pid != "" {
		props["projectId"] = pid
	}

	rec, err := d.store.Create(ctx, "comment", "", props)
	if err != nil {
		return Result{}, err
	}
	_, _ = d.store.Relate(ctx, rec.Ref(), edgeReplyTo, parentRef, nil)
	if targetKind != "" && targetID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeCommentOn, domain.Ref{Kind: targetKind, ID: targetID}, nil)
	}

	relatedTasks := d.collectRelatedTasksForComment(ctx, parentRef, taskID)
	if targetKind != "" && targetID != "" {
		for _, tid := range d.collectRelatedTasksForComment(ctx, domain.Ref{Kind: targetKind, ID: targetID}, "") {
			if !slices.Contains(relatedTasks, tid) {
				relatedTasks = append(relatedTasks, tid)
			}
		}
	}
	for _, tid := range relatedTasks {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeThreadedComment, domain.Ref{Kind: "task", ID: tid}, nil)
	}
	if taskID == "" && len(relatedTasks) > 0 {
		_, _ = d.store.SetProperty(ctx, rec.Ref(), "taskId", relatedTasks[0])
		if fresh, gerr := d.store.Get(ctx, rec.Ref()); gerr == nil {
			rec = fresh
		}
	}

	return Result{
		ActionID: "comment.reply",
		Message:  fmt.Sprintf("Replied to comment %s with %s", parent.ID, rec.ID),
		Done:     rec,
	}, nil
}

func (d *Dispatcher) commentMarkRead(ctx context.Context, args map[string]any) (Result, error) {
	id := strings.TrimSpace(strArg(args, "id"))
	if id == "" {
		return Result{}, fmt.Errorf("comment.mark_read requires --id")
	}
	unread := boolArg(args, "unread", false)
	rec, err := d.patchWithRules(ctx, domain.Ref{Kind: "comment", ID: id}, map[string]any{"unread": unread})
	if err != nil {
		return Result{}, err
	}
	state := "read"
	if unread {
		state = "unread"
	}
	return Result{
		ActionID: "comment.mark_read",
		Message:  fmt.Sprintf("Marked comment %s %s", rec.ID, state),
		Done:     rec,
	}, nil
}

func (d *Dispatcher) commentList(ctx context.Context, args map[string]any) (Result, error) {
	targetKind := strings.TrimSpace(strArg(args, "targetKind"))
	targetID := strings.TrimSpace(strArg(args, "targetId"))
	taskID := strings.TrimSpace(strArg(args, "taskId"))
	unreadOnly := boolArg(args, "unreadOnly", false)

	all, err := d.store.List(ctx, domain.Query{Kind: "comment"})
	if err != nil {
		return Result{}, err
	}
	var taskLinked map[string]bool
	if taskID != "" {
		taskLinked = map[string]bool{}
		rels, _ := d.store.Related(ctx, domain.Ref{Kind: "task", ID: taskID}, "")
		for _, rel := range rels {
			if rel.From.Kind == "comment" {
				taskLinked[rel.From.ID] = true
			}
			if rel.To.Kind == "comment" {
				taskLinked[rel.To.ID] = true
			}
		}
	}

	var out []domain.Record
	for _, c := range all {
		if unreadOnly && !c.BoolProp("unread") {
			continue
		}
		if targetKind != "" && c.StringProp("targetKind") != targetKind {
			continue
		}
		if targetID != "" && c.StringProp("targetId") != targetID {
			continue
		}
		if taskID != "" {
			direct := c.StringProp("taskId") == taskID || (c.StringProp("targetKind") == "task" && c.StringProp("targetId") == taskID)
			if !direct && !taskLinked[c.ID] {
				continue
			}
		}
		out = append(out, c)
	}
	return Result{
		ActionID: "comment.list",
		Message:  fmt.Sprintf("%d comment(s)", len(out)),
		Data:     out,
	}, nil
}

// collectRelatedTasksForComment discovers every task connected to target (directly, via
// relations, or up a comment reply chain) so threaded comments propagate to tasks.
func (d *Dispatcher) collectRelatedTasksForComment(ctx context.Context, target domain.Ref, extraTaskID string) []string {
	var out []string
	seenTask := map[string]bool{}
	addTask := func(tid string) {
		tid = strings.TrimSpace(tid)
		if tid == "" || seenTask[tid] {
			return
		}
		seenTask[tid] = true
		out = append(out, tid)
	}
	addTask(extraTaskID)

	visited := map[domain.Ref]bool{}
	queue := []domain.Ref{target}
	for len(queue) > 0 && len(visited) < 24 {
		cur := queue[0]
		queue = queue[1:]
		if cur.IsZero() || visited[cur] {
			continue
		}
		visited[cur] = true
		if cur.Kind == "task" {
			addTask(cur.ID)
			continue
		}
		if rec, err := d.store.Get(ctx, cur); err == nil {
			addTask(rec.StringProp("taskId"))
			if cur.Kind == "comment" {
				if pid := strings.TrimSpace(rec.StringProp("parentCommentId")); pid != "" {
					queue = append(queue, domain.Ref{Kind: "comment", ID: pid})
				}
				if tk, tid := strings.TrimSpace(rec.StringProp("targetKind")), strings.TrimSpace(rec.StringProp("targetId")); tk != "" && tid != "" {
					queue = append(queue, domain.Ref{Kind: tk, ID: tid})
				}
			}
		}
		rels, err := d.store.Related(ctx, cur, "")
		if err != nil {
			continue
		}
		for _, rel := range rels {
			other := rel.To
			if other == cur {
				other = rel.From
			}
			if other.Kind == "task" {
				addTask(other.ID)
			} else if cur.Kind == "comment" && other.Kind == "comment" && (rel.Edge == edgeReplyTo || rel.Edge == edgeCommentOn) {
				queue = append(queue, other)
			}
		}
	}
	return out
}
