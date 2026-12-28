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
	var (
		res Result
		err error
	)
	switch actionID {
	case "comment.add":
		res, err = d.commentAdd(ctx, args)
	case "comment.reply":
		res, err = d.commentReply(ctx, args)
	case "comment.list":
		res, err = d.commentList(ctx, args)
	default:
		return Result{}, false, nil
	}
	return res, true, err
}

func (d *Dispatcher) createCommentRecord(ctx context.Context, args map[string]any, body, title, targetKind, targetID, taskID, projID, parentID, scope string) (domain.Record, error) {
	paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
	author := strings.TrimSpace(strArg(args, "author"))
	if author == "" && paneID != "" {
		if pane, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			author = pane.Title()
		}
	}
	author = cmp.Or(author, "owner")
	if title == "" {
		first, _, _ := strings.Cut(body, "\n")
		title = domain.CompactTaskTitle(strings.TrimSpace(first))
	}
	props := map[string]any{
		"title": title, "body": body, "author": author,
		"targetKind": targetKind, "targetId": targetID,
		"relationScope": scope, "unread": boolArg(args, "unread", true),
	}
	for _, kv := range [][2]string{{"authorPaneId", paneID}, {"taskId", taskID}, {"projectId", projID}, {"parentCommentId", parentID}} {
		if kv[1] != "" {
			props[kv[0]] = kv[1]
		}
	}
	rec, err := d.store.Create(ctx, "comment", "", props)
	if err != nil {
		return domain.Record{}, err
	}
	targetRef := domain.Ref{Kind: targetKind, ID: targetID}
	if parentID != "" {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeReplyTo, domain.Ref{Kind: "comment", ID: parentID}, nil)
	}
	if !targetRef.IsZero() {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeCommentOn, targetRef, nil)
	}
	if parentID == "" && targetKind == "task" {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeDirectComment, targetRef, nil)
		return rec, nil
	}
	var relatedTasks []string
	if parentID != "" {
		relatedTasks = d.collectRelatedTasksForComment(ctx, domain.Ref{Kind: "comment", ID: parentID}, taskID)
	}
	if !targetRef.IsZero() {
		for _, tid := range d.collectRelatedTasksForComment(ctx, targetRef, taskID) {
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
	return rec, nil
}

func (d *Dispatcher) commentAdd(ctx context.Context, args map[string]any) (Result, error) {
	body := strings.TrimSpace(strArg(args, "body"))
	if body == "" {
		return Result{}, fmt.Errorf("comment.add requires --body")
	}
	targetKind, targetID, taskID := strings.TrimSpace(strArg(args, "targetKind")), strings.TrimSpace(strArg(args, "targetId")), strings.TrimSpace(strArg(args, "taskId"))
	if targetKind == "" && targetID == "" {
		taskID = cmp.Or(taskID, strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")))
		if taskID != "" {
			targetKind, targetID = "task", taskID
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
	scope := "direct"
	if targetKind != "task" {
		scope = "threaded"
	}
	projID := cmp.Or(strings.TrimSpace(strArg(args, "projectId")), strings.TrimSpace(os.Getenv("BRIGHT_PROJECT_ID")))
	rec, err := d.createCommentRecord(ctx, args, body, strings.TrimSpace(strArg(args, "title")), targetKind, targetID, taskID, projID, "", scope)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: "comment.add", Message: fmt.Sprintf("Added comment %s on %s:%s", rec.ID, targetKind, targetID), Done: rec}, nil
}

func (d *Dispatcher) commentReply(ctx context.Context, args map[string]any) (Result, error) {
	parentID, body := strings.TrimSpace(strArg(args, "id")), strings.TrimSpace(strArg(args, "body"))
	if parentID == "" || body == "" {
		return Result{}, fmt.Errorf("comment.reply requires --id and --body")
	}
	parent, err := d.store.Get(ctx, domain.Ref{Kind: "comment", ID: parentID})
	if err != nil {
		return Result{}, err
	}
	targetKind := cmp.Or(strings.TrimSpace(parent.StringProp("targetKind")), "comment")
	targetID := cmp.Or(strings.TrimSpace(parent.StringProp("targetId")), parent.ID)
	rec, err := d.createCommentRecord(ctx, args, body, "", targetKind, targetID, strings.TrimSpace(parent.StringProp("taskId")), strings.TrimSpace(parent.StringProp("projectId")), parent.ID, "threaded")
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: "comment.reply", Message: fmt.Sprintf("Replied to comment %s with %s", parent.ID, rec.ID), Done: rec}, nil
}

func (d *Dispatcher) commentList(ctx context.Context, args map[string]any) (Result, error) {
	targetKind, targetID, taskID := strings.TrimSpace(strArg(args, "targetKind")), strings.TrimSpace(strArg(args, "targetId")), strings.TrimSpace(strArg(args, "taskId"))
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
			if other := otherEnd(rel, domain.Ref{Kind: "task", ID: taskID}); other.Kind == "comment" {
				taskLinked[other.ID] = true
			}
		}
	}
	out := slices.DeleteFunc(all, func(c domain.Record) bool {
		if (unreadOnly && !c.BoolProp("unread")) || (targetKind != "" && c.StringProp("targetKind") != targetKind) || (targetID != "" && c.StringProp("targetId") != targetID) {
			return true
		}
		if taskID != "" {
			direct := c.StringProp("taskId") == taskID || (c.StringProp("targetKind") == "task" && c.StringProp("targetId") == taskID)
			return !direct && !taskLinked[c.ID]
		}
		return false
	})
	return Result{ActionID: "comment.list", Message: fmt.Sprintf("%d comment(s)", len(out)), Data: out}, nil
}

func (d *Dispatcher) collectRelatedTasksForComment(ctx context.Context, target domain.Ref, extraTaskID string) []string {
	var out []string
	seenTask := map[string]bool{}
	addTask := func(tid string) {
		if tid = strings.TrimSpace(tid); tid != "" && !seenTask[tid] {
			seenTask[tid] = true
			out = append(out, tid)
		}
	}
	addTask(extraTaskID)

	visited := map[domain.Ref]bool{}
	for queue := []domain.Ref{target}; len(queue) > 0 && len(visited) < 24; {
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
			other := otherEnd(rel, cur)
			if other.Kind == "task" {
				addTask(other.ID)
			} else if cur.Kind == "comment" && other.Kind == "comment" && (rel.Edge == edgeReplyTo || rel.Edge == edgeCommentOn) {
				queue = append(queue, other)
			}
		}
	}
	return out
}
