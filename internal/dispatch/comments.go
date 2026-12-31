package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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

// commentDraft is a comment before it is saved.
type commentDraft struct {
	body, title, scope               string
	target                           domain.Ref
	taskID, projectID, parentComment string
}

// about is the record that it is on, and task the one that it was made for.
func (c commentDraft) about() domain.Ref { return c.target }
func (c commentDraft) task() string      { return c.taskID }
func (c *commentDraft) rewriteBody(fn func(string) string) {
	c.body = fn(c.body)
}

// answers is the comment that it replies to, if it is a reply.
func (c commentDraft) answers() (domain.Ref, bool) {
	return domain.Ref{Kind: "comment", ID: c.parentComment}, c.parentComment != ""
}

// props are the properties of it. It asks find only, so that a window comes to the same.
func (c commentDraft) props(find finder, paneID string, args map[string]any, defaultUnread bool) map[string]any {
	author := strings.TrimSpace(strArg(args, "author"))
	if author == "" && paneID != "" {
		if pane, ok := find(domain.Ref{Kind: "pane", ID: paneID}); ok {
			author = pane.Title()
		}
	}
	title := c.title
	if title == "" {
		first, _, _ := strings.Cut(c.body, "\n")
		title = domain.CompactTaskTitle(strings.TrimSpace(first))
	}
	props := map[string]any{
		"title": title, "body": c.body, "author": cmp.Or(author, "owner"),
		"targetKind": c.target.Kind, "targetId": c.target.ID,
		"relationScope": c.scope, "unread": boolArg(args, "unread", defaultUnread),
	}
	for _, kv := range [][2]string{{"authorPaneId", paneID}, {"taskId", c.taskID}, {"projectId", c.projectID}, {"parentCommentId", c.parentComment}} {
		if kv[1] != "" {
			props[kv[0]] = kv[1]
		}
	}
	return props
}

func (d *Dispatcher) createCommentRecord(ctx context.Context, args map[string]any, draft commentDraft) (domain.Record, error) {
	draft.rewriteBody(func(body string) string { return d.rewriteMarkdownLinks(ctx, body) })
	props := draft.props(d.saved(ctx), d.callerPaneID(ctx, args), args, store.IsByAgent(ctx))
	targetRef, taskID := draft.about(), draft.task()
	parent, isReply := draft.answers()
	rec, err := d.store.Create(ctx, "comment", strArg(args, newIDArg), props)
	if err != nil {
		return domain.Record{}, err
	}
	if isReply {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeReplyTo, parent, nil)
	}
	if !targetRef.IsZero() {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeCommentOn, targetRef, nil)
	}
	if !isReply && targetRef.Kind == "task" {
		_, _ = d.store.Relate(ctx, rec.Ref(), edgeDirectComment, targetRef, nil)
		return rec, nil
	}
	var relatedTasks []string
	if isReply {
		relatedTasks = d.collectRelatedTasksForComment(ctx, parent, taskID)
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

// newComment reads the arguments of comment.add.
func newComment(args map[string]any) (commentDraft, error) {
	body := strings.TrimSpace(strArg(args, "body"))
	if body == "" {
		return commentDraft{}, fmt.Errorf("comment.add requires --body")
	}
	targetKind, targetID, taskID := strings.TrimSpace(strArg(args, "targetKind")), strings.TrimSpace(strArg(args, "targetId")), strings.TrimSpace(strArg(args, "taskId"))
	if targetKind == "" && targetID == "" {
		taskID = cmp.Or(taskID, domain.Env("TASK_ID"))
		if taskID != "" {
			targetKind, targetID = "task", taskID
		}
	} else if targetKind == "" && targetID != "" {
		if k, id, ok := strings.Cut(targetID, ":"); ok && k != "" && id != "" {
			targetKind, targetID = k, id
		} else {
			return commentDraft{}, fmt.Errorf("comment.add requires --target-kind when --target-id is given")
		}
	}
	if targetKind == "" || targetID == "" {
		return commentDraft{}, fmt.Errorf("comment.add requires a target (--target-kind + --target-id, or --task-id)")
	}
	if targetKind == "task" && taskID == "" {
		taskID = targetID
	}
	scope := "direct"
	if targetKind != "task" {
		scope = "threaded"
	}
	return commentDraft{
		body: body, title: strings.TrimSpace(strArg(args, "title")), scope: scope, target: domain.Ref{Kind: targetKind, ID: targetID},
		taskID: taskID, projectID: cmp.Or(strings.TrimSpace(strArg(args, "projectId")), domain.Env("PROJECT_ID")),
	}, nil
}

// newReply is a comment that answers another one, about the same record.
func newReply(parent domain.Record, body string) commentDraft {
	return commentDraft{
		body: body, scope: "threaded", parentComment: parent.ID, target: domain.Ref{
			Kind: cmp.Or(strings.TrimSpace(parent.StringProp("targetKind")), "comment"),
			ID:   cmp.Or(strings.TrimSpace(parent.StringProp("targetId")), parent.ID),
		},
		taskID: strings.TrimSpace(parent.StringProp("taskId")), projectID: strings.TrimSpace(parent.StringProp("projectId")),
	}
}

func (d *Dispatcher) commentAdd(ctx context.Context, args map[string]any) (Result, error) {
	draft, err := newComment(args)
	if err != nil {
		return Result{}, err
	}
	rec, err := d.createCommentRecord(ctx, args, draft)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: "comment.add", Message: fmt.Sprintf("Added comment %s on %s", rec.ID, draft.about()), Done: rec}, nil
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
	rec, err := d.createCommentRecord(ctx, args, newReply(parent, body))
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
