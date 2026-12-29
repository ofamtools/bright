package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestUniversalCommentsDirectThreadedAndReadStatus(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)

	taskRec, err := st.Create(ctx, "task", "task-c1", map[string]any{"title": "Main task", "status": "todo"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	docRec, err := st.Create(ctx, "document", "doc-c1", map[string]any{"title": "Design doc", "taskId": taskRec.ID})
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}

	// 1. Direct comment on a task creates comment_on + direct_comment.
	resDirect, err := d.Execute(ctx, "comment.add", map[string]any{
		"targetKind": "task",
		"targetId":   taskRec.ID,
		"body":       "Direct task comment",
	})
	if err != nil {
		t.Fatalf("comment.add direct: %v", err)
	}
	directRec := resDirect.Data.(domain.Record)
	if directRec.StringProp("relationScope") != "direct" || !directRec.BoolProp("unread") {
		t.Fatalf("unexpected direct comment props: %+v", directRec.Props)
	}

	// 2. Comment on a document linked to a task propagates threaded_comment to the task.
	resDoc, err := d.Execute(ctx, "comment.add", map[string]any{
		"targetKind": "document",
		"targetId":   docRec.ID,
		"body":       "Feedback on linked doc",
	})
	if err != nil {
		t.Fatalf("comment.add on doc: %v", err)
	}
	docComment := resDoc.Data.(domain.Record)
	if docComment.StringProp("relationScope") != "threaded" || docComment.StringProp("taskId") != taskRec.ID {
		t.Fatalf("expected threaded comment linked to %s, got %+v", taskRec.ID, docComment.Props)
	}

	// 3. Threaded reply to a comment propagates threaded_comment to the task.
	resReply, err := d.Execute(ctx, "comment.reply", map[string]any{
		"id":   directRec.ID,
		"body": "Threaded reply to direct comment",
	})
	if err != nil {
		t.Fatalf("comment.reply: %v", err)
	}
	replyRec := resReply.Data.(domain.Record)
	if replyRec.StringProp("parentCommentId") != directRec.ID || replyRec.StringProp("relationScope") != "threaded" {
		t.Fatalf("unexpected reply props: %+v", replyRec.Props)
	}

	// 4. comment.list for task returns all 3 comments (1 direct + 2 threaded).
	resList, err := d.Execute(ctx, "comment.list", map[string]any{"taskId": taskRec.ID})
	if err != nil {
		t.Fatalf("comment.list: %v", err)
	}
	listed := resList.Data.([]domain.Record)
	if len(listed) != 3 {
		t.Fatalf("comment.list count = %d, want 3", len(listed))
	}

	// 5. Mark comment read updates unread=false.
	if _, err := d.Execute(ctx, "comment.mark_read", map[string]any{"id": directRec.ID}); err != nil {
		t.Fatalf("comment.mark_read: %v", err)
	}
	resUnread, err := d.Execute(ctx, "comment.list", map[string]any{"taskId": taskRec.ID, "unreadOnly": true})
	if err != nil {
		t.Fatalf("comment.list unreadOnly: %v", err)
	}
	if unread := resUnread.Data.([]domain.Record); len(unread) != 2 {
		t.Fatalf("unread comment count = %d, want 2", len(unread))
	}
}

func TestTasksRenderToggleActions(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)

	// Toggle gradient speed frame -> half_sec -> frame.
	if _, err := d.Execute(ctx, "task.toggle_gradient_speed", nil); err != nil {
		t.Fatalf("toggle speed 1: %v", err)
	}
	sRec, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_gradient_speed"})
	if got := sRec.StringProp("value"); got != "half_sec" {
		t.Fatalf("speed after 1st toggle = %q, want half_sec", got)
	}
	if _, err := d.Execute(ctx, "task.toggle_gradient_speed", nil); err != nil {
		t.Fatalf("toggle speed 2: %v", err)
	}
	sRec, _ = st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_gradient_speed"})
	if got := sRec.StringProp("value"); got != "frame" {
		t.Fatalf("speed after 2nd toggle = %q, want frame", got)
	}

	// Toggle gradient enabled & detail_right.
	if _, err := d.Execute(ctx, "task.toggle_gradient", nil); err != nil {
		t.Fatalf("toggle gradient: %v", err)
	}
	gRec, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_running_gradient"})
	if gRec.BoolProp("value") {
		t.Fatal("expected ui.tasks_running_gradient toggled to false")
	}

	if _, err := d.Execute(ctx, "task.toggle_detail_right", nil); err != nil {
		t.Fatalf("toggle detail right: %v", err)
	}
	drRec, _ := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.tasks_detail_right"})
	if !drRec.BoolProp("value") {
		t.Fatal("expected ui.tasks_detail_right toggled to true")
	}
}
