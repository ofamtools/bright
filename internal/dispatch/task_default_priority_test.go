package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestTaskDefaultPriorityIsP2(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)

	// Seeded task noun schema declares priority default "p2".
	nounRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "task"})
	if err != nil {
		t.Fatalf("get noun:task: %v", err)
	}
	propSpec, ok := nounRec.NounSchema().PropertySpec("priority")
	if !ok {
		t.Fatal("noun:task missing priority property spec")
	}
	if propSpec.Default != "p2" {
		t.Fatalf("noun:task priority default = %v, want %q", propSpec.Default, "p2")
	}

	// task.create without priority defaults to "p2".
	createRes, err := disp.Execute(ctx, "task.create", map[string]any{
		"title": "Standard backlog task",
	})
	if err != nil {
		t.Fatalf("task.create: %v", err)
	}
	parent := createRes.Data.(domain.Record)
	if got := parent.StringProp("priority"); got != "p2" {
		t.Fatalf("task.create default priority = %q, want %q", got, "p2")
	}

	// task.add_subtask without priority gets "p2" under a default-priority parent.
	subRes, err := disp.Execute(ctx, "task.add_subtask", map[string]any{
		"id":    parent.ID,
		"title": "Child subtask",
	})
	if err != nil {
		t.Fatalf("task.add_subtask: %v", err)
	}
	sub := subRes.Data.(domain.Record)
	if got := sub.StringProp("priority"); got != "p2" {
		t.Fatalf("task.add_subtask default priority = %q, want %q", got, "p2")
	}

	// task.add_subtask under a parent with unset priority still falls back to "p2".
	bareParent, err := st.Create(ctx, "task", "", map[string]any{"title": "Bare parent"})
	if err != nil {
		t.Fatalf("create bare parent: %v", err)
	}
	bareSubRes, err := disp.Execute(ctx, "task.add_subtask", map[string]any{
		"id":    bareParent.ID,
		"title": "Bare child",
	})
	if err != nil {
		t.Fatalf("task.add_subtask on bare parent: %v", err)
	}
	bareSub := bareSubRes.Data.(domain.Record)
	if got := bareSub.StringProp("priority"); got != "p2" {
		t.Fatalf("task.add_subtask on bare parent priority = %q, want %q", got, "p2")
	}

	// Explicit priority ("p0", "p1") is respected on task.create.
	for _, want := range []string{"p0", "p1"} {
		res, err := disp.Execute(ctx, "task.create", map[string]any{
			"title":    "Explicit " + want,
			"priority": want,
		})
		if err != nil {
			t.Fatalf("task.create explicit %s: %v", want, err)
		}
		rec := res.Data.(domain.Record)
		if got := rec.StringProp("priority"); got != want {
			t.Fatalf("task.create explicit priority = %q, want %q", got, want)
		}
	}

	// slack.promote_task creates a task with default priority "p2".
	slackRec, err := st.Create(ctx, "slack_message", "", map[string]any{
		"title":   "Investigate flaky check",
		"channel": "#eng",
	})
	if err != nil {
		t.Fatalf("create slack_message: %v", err)
	}
	promRes, err := disp.Execute(ctx, "slack.promote_task", map[string]any{"id": slackRec.ID})
	if err != nil {
		t.Fatalf("slack.promote_task: %v", err)
	}
	promTask := promRes.Data.(domain.Record)
	if got := promTask.StringProp("priority"); got != "p2" {
		t.Fatalf("slack.promote_task priority = %q, want %q", got, "p2")
	}

	// task.assign creating a new task by name uses default priority "p2".
	linkRec, err := st.Create(ctx, "link", "", map[string]any{
		"title": "Design doc",
		"url":   "https://example.com/design",
	})
	if err != nil {
		t.Fatalf("create link: %v", err)
	}
	if _, err := disp.Execute(ctx, "task.assign", map[string]any{
		"kind":  "link",
		"id":    linkRec.ID,
		"tasks": []string{"Brand New Assigned Task"},
	}); err != nil {
		t.Fatalf("task.assign new task: %v", err)
	}
	tasks, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	foundAssigned := false
	for _, tk := range tasks {
		if tk.Title() == "Brand New Assigned Task" {
			foundAssigned = true
			if got := tk.StringProp("priority"); got != "p2" {
				t.Fatalf("task.assign created task priority = %q, want %q", got, "p2")
			}
		}
	}
	if !foundAssigned {
		t.Fatal("task.assign did not create expected task")
	}
}

func TestAddSubtaskNeedsAParent(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)
	before, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Execute(ctx, "task.add_subtask", map[string]any{"title": "Orphan"}); err == nil {
		t.Fatal("task.add_subtask without id must fail")
	}
	after, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("task.add_subtask without id made a task: %d, want %d", len(after), len(before))
	}
}
